// Package clip is the practice clips of a song.
//
// Rules (Phase 0 and Phase 6):
//   - whoever can see a song sees its clips and may add one, player or not;
//     a song has as many clips as people add
//   - a clip is deleted by the member who added it, or by MANAGER and ADMIN
//   - clips are not edited: a wrong link is deleted and added again
//   - clips of members who left the club stay
//   - nothing changes on a cancelled event until it is restored
//
// Writes trust the role in the access token, like songs: a clip changes
// nobody's account or rights.
package clip

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
)

var ErrNotFound = errors.New("clip: not found")

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	List(ctx context.Context, songID uuid.UUID) ([]Clip, error)
	Owner(ctx context.Context, id uuid.UUID) (Owner, error) // ErrNotFound if none
	Comments(ctx context.Context, clipID uuid.UUID) ([]Comment, error)
	CommentOwner(ctx context.Context, id uuid.UUID) (CommentOwner, error) // ErrCommentNotFound if none
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

type txStore interface {
	// ShareLockEvent: other changes may run at the same time, but the event
	// is not cancelled, nor its songs hidden, halfway.
	ShareLockEvent(ctx context.Context, id uuid.UUID) (event.Event, error)
	// CreateLink returns song.ErrNotFound if the song was just deleted.
	CreateLink(ctx context.Context, songID, userID uuid.UUID, f LinkFields) (uuid.UUID, error)
	Delete(ctx context.Context, id uuid.UUID) error // ErrNotFound if none
	// CreateComment returns ErrNotFound if the clip was just deleted.
	CreateComment(ctx context.Context, clipID, userID uuid.UUID, content string) (uuid.UUID, error)
	UpdateComment(ctx context.Context, id uuid.UUID, content string) error // ErrCommentNotFound if none
	DeleteComment(ctx context.Context, id uuid.UUID) error                 // ErrCommentNotFound if none
}

// songs gives the song as the caller may see it: to members, songs of an
// unannounced list or a cancelled event do not exist.
type songs interface {
	Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (song.Song, error)
}

type Service struct {
	store  store
	songs  songs
	logger *slog.Logger
	now    func() time.Time
}

func NewService(s store, sg songs, logger *slog.Logger) *Service {
	return &Service{store: s, songs: sg, logger: logger, now: time.Now}
}

func isManager(actor auth.Principal) bool { return actor.Role.AtLeast(auth.RoleManager) }

func canDelete(actor auth.Principal, uploadedBy uuid.UUID) bool {
	return actor.UserID == uploadedBy || isManager(actor)
}

// writable re-checks the locked event: it may have been cancelled, or its song
// list hidden, since the song was read.
func writable(actor auth.Principal, e event.Event) error {
	if e.SongsPublishedAt == nil && !isManager(actor) {
		return song.ErrNotFound
	}
	if e.Cancelled() {
		return event.ErrCancelled
	}
	return nil
}

// visibleClip finds a clip and its song. A clip of a song the caller cannot see
// does not exist for them.
func (s *Service) visibleClip(ctx context.Context, actor auth.Principal, id uuid.UUID) (Owner, song.Song, error) {
	owner, err := s.store.Owner(ctx, id)
	if err != nil {
		return Owner{}, song.Song{}, err
	}
	sg, err := s.songs.Get(ctx, actor, owner.SongID)
	if errors.Is(err, song.ErrNotFound) {
		return Owner{}, song.Song{}, ErrNotFound
	}
	if err != nil {
		return Owner{}, song.Song{}, err
	}
	return owner, sg, nil
}

// inEvent runs fn in a transaction with the event locked, after checking that
// the event can still be changed.
func (s *Service) inEvent(ctx context.Context, actor auth.Principal, eventID uuid.UUID, fn func(tx txStore) error) error {
	return s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.ShareLockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := writable(actor, e); err != nil {
			return err
		}
		return fn(tx)
	})
}

// List returns every clip of a song the caller can see.
func (s *Service) List(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error) {
	if _, err := s.songs.Get(ctx, actor, songID); err != nil {
		return List{}, err
	}
	return s.list(ctx, actor, songID)
}

func (s *Service) list(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error) {
	clips, err := s.store.List(ctx, songID)
	if err != nil {
		return List{}, err
	}
	for i := range clips {
		clips[i].CanDelete = canDelete(actor, clips[i].UploadedBy.UserID)
	}
	return List{SongID: songID, Clips: clips}, nil
}

// AddLink adds a link clip. It answers with the song's updated clips.
func (s *Service) AddLink(ctx context.Context, actor auth.Principal, songID uuid.UUID, in LinkInput) (List, error) {
	f, err := in.parse(event.DateIn(s.now(), event.Bangkok))
	if err != nil {
		return List{}, err
	}
	sg, err := s.songs.Get(ctx, actor, songID)
	if err != nil {
		return List{}, err
	}
	var id uuid.UUID
	err = s.inEvent(ctx, actor, sg.EventID, func(tx txStore) error {
		var err error
		id, err = tx.CreateLink(ctx, songID, actor.UserID, f)
		return err
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "clip added",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("song_id", songID.String()),
		slog.String("clip_id", id.String()),
		slog.String("type", string(TypeLink)),
	)
	return s.list(ctx, actor, songID)
}

// Delete removes a clip and its comments. It answers with the song's updated clips.
func (s *Service) Delete(ctx context.Context, actor auth.Principal, id uuid.UUID) (List, error) {
	owner, sg, err := s.visibleClip(ctx, actor, id)
	if err != nil {
		return List{}, err
	}
	if !canDelete(actor, owner.UploadedBy) {
		return List{}, auth.ErrForbidden
	}
	err = s.inEvent(ctx, actor, sg.EventID, func(tx txStore) error {
		return tx.Delete(ctx, id)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "clip deleted",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("song_id", owner.SongID.String()),
		slog.String("clip_id", id.String()),
		slog.String("uploaded_by", owner.UploadedBy.String()),
	)
	return s.list(ctx, actor, owner.SongID)
}

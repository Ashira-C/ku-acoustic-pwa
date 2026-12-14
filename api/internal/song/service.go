// Package song is the songs of an event and who plays which part in them.
//
// Rules (decided 2026-12-15):
//   - a song belongs to one event; MANAGER and ADMIN add, edit and delete songs
//     and choose the players
//   - players come only from the event's sign-ups, in a part they signed up
//     for (the database enforces this with a foreign key to event_signups);
//     a part may have several players, and one member may play several parts
//   - the management team builds the list first and announces (publishes) it;
//     before that members see no songs, and after it they see every song and
//     its players
//   - nothing changes on a cancelled event until it is restored
//
// Writes trust the role in the access token, like events: changing a song
// changes nobody's account or rights.
package song

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

var (
	ErrNotFound = errors.New("song: not found")
	// ErrNotSignedUp: a player must have signed up for the event in that part.
	ErrNotSignedUp = errors.New("song: member did not sign up for the event in that part")
	// ErrMemberInactive: INACTIVE and ALUMNI members are not added to songs
	// (one already in a song stays until the team changes it).
	ErrMemberInactive = errors.New("song: member is not active")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	Parts(ctx context.Context) ([]Part, error)
	GetSong(ctx context.Context, id uuid.UUID) (Record, error) // ErrNotFound if none
	ListSongs(ctx context.Context, eventID uuid.UUID) ([]Record, error)
	Players(ctx context.Context, songIDs []uuid.UUID) ([]PlayerRow, error)
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

type txStore interface {
	// ShareLockEvent: other song changes may run at the same time, but the
	// event is not cancelled or published halfway (event.ErrNotFound if none).
	ShareLockEvent(ctx context.Context, id uuid.UUID) (event.Event, error)
	// LockEvent locks the event row for an update of the event itself.
	LockEvent(ctx context.Context, id uuid.UUID) (event.Event, error)
	LockSong(ctx context.Context, id uuid.UUID) (Record, error) // ErrNotFound if none
	CreateSong(ctx context.Context, eventID uuid.UUID, f Fields) (Record, error)
	UpdateSong(ctx context.Context, id uuid.UUID, f Fields) error
	DeleteSong(ctx context.Context, id uuid.UUID) error
	SetPublished(ctx context.Context, eventID uuid.UUID, published bool) error
	Players(ctx context.Context, songIDs []uuid.UUID) ([]PlayerRow, error)
	// ActiveMembers share-locks the members and reports who is ACTIVE; IDs
	// that do not exist are missing from the map.
	ActiveMembers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	// ReplacePlayers makes the list the song's players (ErrNotSignedUp if a
	// pair is not one of the event's sign-ups).
	ReplacePlayers(ctx context.Context, songID, eventID uuid.UUID, players []Assignment) error
}

// events gives the event as the caller may see it: cancelled events do not
// exist for members.
type events interface {
	Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error)
}

type Service struct {
	store  store
	events events
	logger *slog.Logger
}

func NewService(s store, ev events, logger *slog.Logger) *Service {
	return &Service{store: s, events: ev, logger: logger}
}

func isManager(actor auth.Principal) bool { return actor.Role.AtLeast(auth.RoleManager) }

// canSeeSongs: the management team always; members once the list is published.
func canSeeSongs(actor auth.Principal, e event.Event) bool {
	return isManager(actor) || e.SongsPublishedAt != nil
}

// writable: nothing changes on a cancelled event until it is restored.
func writable(e event.Event) error {
	if e.Cancelled() {
		return event.ErrCancelled
	}
	return nil
}

// List returns the songs of an event (empty for members until published).
func (s *Service) List(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error) {
	e, err := s.events.Get(ctx, actor, eventID)
	if err != nil {
		return List{}, err
	}
	l := List{EventID: e.ID, Published: e.SongsPublishedAt != nil, PublishedAt: e.SongsPublishedAt, Songs: []Song{}}
	if !canSeeSongs(actor, e) {
		return l, nil
	}
	recs, err := s.store.ListSongs(ctx, eventID)
	if err != nil {
		return List{}, err
	}
	if l.Songs, err = s.withPlayers(ctx, recs); err != nil {
		return List{}, err
	}
	return l, nil
}

// Get returns one song. To members, a song of an unpublished list (or of a
// cancelled event) does not exist.
func (s *Service) Get(ctx context.Context, actor auth.Principal, songID uuid.UUID) (Song, error) {
	rec, err := s.store.GetSong(ctx, songID)
	if err != nil {
		return Song{}, err
	}
	e, err := s.events.Get(ctx, actor, rec.EventID)
	if errors.Is(err, event.ErrNotFound) {
		return Song{}, ErrNotFound
	}
	if err != nil {
		return Song{}, err
	}
	if !canSeeSongs(actor, e) {
		return Song{}, ErrNotFound
	}
	songs, err := s.withPlayers(ctx, []Record{rec})
	if err != nil {
		return Song{}, err
	}
	return songs[0], nil
}

func (s *Service) withPlayers(ctx context.Context, recs []Record) ([]Song, error) {
	if len(recs) == 0 {
		return []Song{}, nil
	}
	parts, err := s.store.Parts(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(recs))
	for i, r := range recs {
		ids[i] = r.ID
	}
	rows, err := s.store.Players(ctx, ids)
	if err != nil {
		return nil, err
	}
	return buildSongs(recs, parts, rows), nil
}

// Create adds a song to an event. It answers with the event's updated list.
func (s *Service) Create(ctx context.Context, actor auth.Principal, eventID uuid.UUID, in Input) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	f, err := in.parse()
	if err != nil {
		return List{}, err
	}
	var rec Record
	err = s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.ShareLockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := writable(e); err != nil {
			return err
		}
		rec, err = tx.CreateSong(ctx, eventID, f)
		return err
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "song created",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("event_id", eventID.String()),
		slog.String("song_id", rec.ID.String()),
		slog.String("title", rec.Title),
	)
	return s.List(ctx, actor, eventID)
}

// inSong runs fn with the song and its event locked, after checking that the
// event can be changed. The event is locked first (same order as Create and
// event cancellation), then the song.
func (s *Service) inSong(ctx context.Context, songID uuid.UUID, fn func(tx txStore, rec Record) error) (Record, error) {
	// A song never moves to another event, so its event_id can be read
	// before the locks are taken.
	first, err := s.store.GetSong(ctx, songID)
	if err != nil {
		return Record{}, err
	}
	var rec Record
	err = s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.ShareLockEvent(ctx, first.EventID)
		if err != nil {
			return err
		}
		if err := writable(e); err != nil {
			return err
		}
		if rec, err = tx.LockSong(ctx, songID); err != nil {
			return err // deleted in the meantime
		}
		return fn(tx, rec)
	})
	return rec, err
}

// Update changes some details of a song.
func (s *Service) Update(ctx context.Context, actor auth.Principal, songID uuid.UUID, ch Change) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	if ch.empty() {
		return List{}, invalid("body", "nothing to change")
	}
	rec, err := s.inSong(ctx, songID, func(tx txStore, rec Record) error {
		f, err := ch.apply(rec.fields())
		if err != nil {
			return err
		}
		return tx.UpdateSong(ctx, songID, f)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "song updated",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("song_id", songID.String()),
	)
	return s.List(ctx, actor, rec.EventID)
}

// Delete removes a song and who plays it.
func (s *Service) Delete(ctx context.Context, actor auth.Principal, songID uuid.UUID) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	rec, err := s.inSong(ctx, songID, func(tx txStore, _ Record) error {
		return tx.DeleteSong(ctx, songID)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "song deleted",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("event_id", rec.EventID.String()),
		slog.String("song_id", songID.String()),
		slog.String("title", rec.Title),
	)
	return s.List(ctx, actor, rec.EventID)
}

// SetPlayers replaces who plays which part in a song. Sending the same list
// again changes nothing, so a retried request is safe.
func (s *Service) SetPlayers(ctx context.Context, actor auth.Principal, songID uuid.UUID, players []Assignment) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	players, err := cleanAssignments(players)
	if err != nil {
		return List{}, err
	}
	rec, err := s.inSong(ctx, songID, func(tx txStore, rec Record) error {
		current, err := tx.Players(ctx, []uuid.UUID{songID})
		if err != nil {
			return err
		}
		if err := checkNewPlayersActive(ctx, tx, current, players); err != nil {
			return err
		}
		return tx.ReplacePlayers(ctx, songID, rec.EventID, players)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "song players saved",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("song_id", songID.String()),
		slog.Int("players", len(players)),
	)
	return s.List(ctx, actor, rec.EventID)
}

// checkNewPlayersActive: members added to the song must be ACTIVE. Members
// already in it may stay after leaving the club, so saving another change
// to the song does not fail because of them.
func checkNewPlayersActive(ctx context.Context, tx txStore, current []PlayerRow, players []Assignment) error {
	already := make(map[uuid.UUID]bool, len(current))
	for _, p := range current {
		already[p.UserID] = true
	}
	var added []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	for _, p := range players {
		if !already[p.UserID] && !seen[p.UserID] {
			seen[p.UserID] = true
			added = append(added, p.UserID)
		}
	}
	if len(added) == 0 {
		return nil
	}
	active, err := tx.ActiveMembers(ctx, added)
	if err != nil {
		return err
	}
	for _, id := range added {
		isActive, exists := active[id]
		if !exists {
			return ErrNotSignedUp // not a member at all, so not signed up either
		}
		if !isActive {
			return ErrMemberInactive
		}
	}
	return nil
}

// Publish announces the song list to members (published = true) or hides it
// again (false). Sending the current state again changes nothing.
func (s *Service) Publish(ctx context.Context, actor auth.Principal, eventID uuid.UUID, published bool) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	changed := false
	err := s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.LockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := writable(e); err != nil {
			return err
		}
		if (e.SongsPublishedAt != nil) == published {
			return nil
		}
		changed = true
		return tx.SetPublished(ctx, eventID, published)
	})
	if err != nil {
		return List{}, err
	}
	if changed {
		msg := "song list unpublished"
		if published {
			msg = "song list published"
		}
		s.logger.InfoContext(ctx, msg,
			slog.String("by_user_id", actor.UserID.String()),
			slog.String("event_id", eventID.String()),
		)
	}
	return s.List(ctx, actor, eventID)
}

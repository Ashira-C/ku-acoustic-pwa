package clip

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
)

const (
	foreignKeyViolation = "23503"
	songForeignKey      = "practice_clips_song_id_fkey"
	clipForeignKey      = "clip_comments_clip_id_fkey"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

func (r *Repository) List(ctx context.Context, songID uuid.UUID) ([]Clip, error) {
	rows, err := r.q.ListSongClips(ctx, songID)
	if err != nil {
		return nil, fmt.Errorf("list clips: %w", err)
	}
	clips := make([]Clip, 0, len(rows))
	for _, row := range rows {
		clips = append(clips, Clip{
			ID:         row.ID,
			SongID:     row.SongID,
			Type:       Type(row.Type),
			URL:        row.Url,
			Note:       row.Note,
			RecordedOn: event.DateFromDB(row.RecordedOn),
			UploadedBy: Person{
				UserID:   row.UserID,
				Nickname: row.Nickname,
				Name:     row.Name,
				Status:   string(row.UserStatus),
			},
			CreatedAt:    row.CreatedAt,
			CommentCount: int(row.CommentCount),
		})
	}
	return clips, nil
}

func (r *Repository) Owner(ctx context.Context, id uuid.UUID) (Owner, error) {
	row, err := r.q.GetClipOwner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Owner{}, ErrNotFound
	}
	if err != nil {
		return Owner{}, fmt.Errorf("get clip owner: %w", err)
	}
	return Owner{SongID: row.SongID, UploadedBy: row.UploadedBy}, nil
}

func (r *Repository) Comments(ctx context.Context, clipID uuid.UUID) ([]Comment, error) {
	rows, err := r.q.ListClipComments(ctx, clipID)
	if err != nil {
		return nil, fmt.Errorf("list clip comments: %w", err)
	}
	comments := make([]Comment, 0, len(rows))
	for _, row := range rows {
		comments = append(comments, Comment{
			ID:     row.ID,
			ClipID: row.ClipID,
			Author: Person{
				UserID:   row.UserID,
				Nickname: row.Nickname,
				Name:     row.Name,
				Status:   string(row.UserStatus),
			},
			Content:   row.Content,
			CreatedAt: row.CreatedAt,
			EditedAt:  row.EditedAt,
		})
	}
	return comments, nil
}

func (r *Repository) CommentOwner(ctx context.Context, id uuid.UUID) (CommentOwner, error) {
	row, err := r.q.GetCommentOwner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return CommentOwner{}, ErrCommentNotFound
	}
	if err != nil {
		return CommentOwner{}, fmt.Errorf("get comment owner: %w", err)
	}
	return CommentOwner{ClipID: row.ClipID, AuthorID: row.AuthorID}, nil
}

func (r *Repository) InTx(ctx context.Context, fn func(tx txStore) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after Commit is a no-op, so this is safe on every path.
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := fn(txRepository{q: r.q.WithTx(tx)}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// txRepository is the txStore handed to InTx callbacks.
type txRepository struct {
	q *db.Queries
}

func (t txRepository) ShareLockEvent(ctx context.Context, id uuid.UUID) (event.Event, error) {
	row, err := t.q.LockEventForSongs(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return event.Event{}, event.ErrNotFound
	}
	if err != nil {
		return event.Event{}, fmt.Errorf("share-lock event: %w", err)
	}
	return event.FromRow(row), nil
}

func (t txRepository) CreateLink(ctx context.Context, songID, userID uuid.UUID, f LinkFields) (uuid.UUID, error) {
	id, err := t.q.CreateLinkClip(ctx, db.CreateLinkClipParams{
		SongID:     songID,
		UploadedBy: userID,
		Url:        f.URL,
		Note:       f.Note,
		RecordedOn: f.RecordedOn.Time(),
	})
	if violatesForeignKey(err, songForeignKey) {
		return uuid.Nil, song.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create link clip: %w", err)
	}
	return id, nil
}

func (t txRepository) Delete(ctx context.Context, id uuid.UUID) error {
	n, err := t.q.DeleteClip(ctx, id)
	if err != nil {
		return fmt.Errorf("delete clip: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (t txRepository) CreateComment(ctx context.Context, clipID, userID uuid.UUID, content string) (uuid.UUID, error) {
	id, err := t.q.CreateClipComment(ctx, db.CreateClipCommentParams{
		ClipID: clipID, AuthorID: userID, Content: content,
	})
	if violatesForeignKey(err, clipForeignKey) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create clip comment: %w", err)
	}
	return id, nil
}

func (t txRepository) UpdateComment(ctx context.Context, id uuid.UUID, content string) error {
	n, err := t.q.UpdateClipComment(ctx, db.UpdateClipCommentParams{ID: id, Content: content})
	if err != nil {
		return fmt.Errorf("update clip comment: %w", err)
	}
	if n == 0 {
		return ErrCommentNotFound
	}
	return nil
}

func (t txRepository) DeleteComment(ctx context.Context, id uuid.UUID) error {
	n, err := t.q.DeleteClipComment(ctx, id)
	if err != nil {
		return fmt.Errorf("delete clip comment: %w", err)
	}
	if n == 0 {
		return ErrCommentNotFound
	}
	return nil
}

func violatesForeignKey(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation && pgErr.ConstraintName == constraint
}

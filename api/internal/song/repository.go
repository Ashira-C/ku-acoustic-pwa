package song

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
)

// song_assignments (event_id, user_id, part_id) → event_signups
const foreignKeyViolation = "23503"

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

func (r *Repository) Parts(ctx context.Context) ([]Part, error) {
	rows, err := r.q.ListParts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list parts: %w", err)
	}
	parts := make([]Part, 0, len(rows))
	for _, p := range rows {
		parts = append(parts, Part{ID: p.ID, Name: p.Name})
	}
	return parts, nil
}

func (r *Repository) GetSong(ctx context.Context, id uuid.UUID) (Record, error) {
	row, err := r.q.GetSongByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("get song: %w", err)
	}
	return toRecord(row), nil
}

func (r *Repository) ListSongs(ctx context.Context, eventID uuid.UUID) ([]Record, error) {
	rows, err := r.q.ListEventSongs(ctx, eventID)
	if err != nil {
		return nil, fmt.Errorf("list songs: %w", err)
	}
	recs := make([]Record, 0, len(rows))
	for _, row := range rows {
		recs = append(recs, toRecord(row))
	}
	return recs, nil
}

func (r *Repository) Players(ctx context.Context, songIDs []uuid.UUID) ([]PlayerRow, error) {
	return players(ctx, r.q, songIDs)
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

func (t txRepository) LockEvent(ctx context.Context, id uuid.UUID) (event.Event, error) {
	row, err := t.q.LockEventByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return event.Event{}, event.ErrNotFound
	}
	if err != nil {
		return event.Event{}, fmt.Errorf("lock event: %w", err)
	}
	return event.FromRow(row), nil
}

func (t txRepository) LockSong(ctx context.Context, id uuid.UUID) (Record, error) {
	row, err := t.q.LockSongByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("lock song: %w", err)
	}
	return toRecord(row), nil
}

func (t txRepository) CreateSong(ctx context.Context, eventID uuid.UUID, f Fields) (Record, error) {
	row, err := t.q.CreateSong(ctx, db.CreateSongParams{
		EventID:   eventID,
		Title:     f.Title,
		Artist:    f.Artist,
		Important: f.Important,
	})
	if err != nil {
		return Record{}, fmt.Errorf("create song: %w", err)
	}
	return toRecord(row), nil
}

func (t txRepository) UpdateSong(ctx context.Context, id uuid.UUID, f Fields) error {
	err := t.q.UpdateSong(ctx, db.UpdateSongParams{
		ID:        id,
		Title:     f.Title,
		Artist:    f.Artist,
		Important: f.Important,
	})
	if err != nil {
		return fmt.Errorf("update song: %w", err)
	}
	return nil
}

func (t txRepository) DeleteSong(ctx context.Context, id uuid.UUID) error {
	if err := t.q.DeleteSong(ctx, id); err != nil {
		return fmt.Errorf("delete song: %w", err)
	}
	return nil
}

func (t txRepository) SetPublished(ctx context.Context, eventID uuid.UUID, published bool) error {
	err := t.q.SetSongsPublished(ctx, db.SetSongsPublishedParams{ID: eventID, Published: published})
	if err != nil {
		return fmt.Errorf("set songs published: %w", err)
	}
	return nil
}

func (t txRepository) Players(ctx context.Context, songIDs []uuid.UUID) ([]PlayerRow, error) {
	return players(ctx, t.q, songIDs)
}

func (t txRepository) ActiveMembers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := t.q.LockUserStatuses(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock user statuses: %w", err)
	}
	active := make(map[uuid.UUID]bool, len(rows))
	for _, row := range rows {
		active[row.ID] = row.Status == db.UserStatusACTIVE
	}
	return active, nil
}

func (t txRepository) ReplacePlayers(ctx context.Context, songID, eventID uuid.UUID, list []Assignment) error {
	if err := t.q.DeleteSongAssignments(ctx, songID); err != nil {
		return fmt.Errorf("remove old players: %w", err)
	}
	for _, a := range list {
		err := t.q.AddSongAssignment(ctx, db.AddSongAssignmentParams{
			SongID: songID, EventID: eventID, UserID: a.UserID, PartID: a.PartID,
		})
		if isPgError(err, foreignKeyViolation) {
			return ErrNotSignedUp
		}
		if err != nil {
			return fmt.Errorf("add player: %w", err)
		}
	}
	return nil
}

func players(ctx context.Context, q *db.Queries, songIDs []uuid.UUID) ([]PlayerRow, error) {
	rows, err := q.ListSongAssignments(ctx, songIDs)
	if err != nil {
		return nil, fmt.Errorf("list song players: %w", err)
	}
	out := make([]PlayerRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, PlayerRow{
			SongID:   row.SongID,
			UserID:   row.UserID,
			PartID:   row.PartID,
			Nickname: row.Nickname,
			Name:     row.Name,
			Status:   string(row.UserStatus),
		})
	}
	return out, nil
}

func toRecord(row db.Song) Record {
	return Record{
		ID:        row.ID,
		EventID:   row.EventID,
		Title:     row.Title,
		Artist:    row.Artist,
		Important: row.Important,
	}
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

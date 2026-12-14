package event

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

// Repository is the only layer of this package that talks to sqlc.
// It needs the pool (not just Queries) to start transactions.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

func (r *Repository) ListEvents(ctx context.Context, status Status) ([]Event, error) {
	rows, err := r.q.ListEventsByStatus(ctx, db.EventStatus(status))
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	events := make([]Event, 0, len(rows))
	for _, row := range rows {
		events = append(events, toEvent(row))
	}
	return events, nil
}

func (r *Repository) GetEvent(ctx context.Context, id uuid.UUID) (Event, error) {
	row, err := r.q.GetEventByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("get event: %w", err)
	}
	return toEvent(row), nil
}

func (r *Repository) CreateEvent(ctx context.Context, f Fields) (Event, error) {
	row, err := r.q.CreateEvent(ctx, db.CreateEventParams{
		Title:              f.Title,
		Description:        f.Description,
		Location:           f.Location,
		RehearsalStartDate: f.RehearsalStartDate.Time(),
		DressRehearsalDate: dbDate(f.DressRehearsalDate),
		PerformanceDate:    f.PerformanceDate.Time(),
		SignupDeadline:     f.SignupDeadline,
		WeekendRehearsals:  f.WeekendRehearsals,
	})
	if err != nil {
		return Event{}, fmt.Errorf("create event: %w", err)
	}
	return toEvent(row), nil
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

func (t txRepository) LockEvent(ctx context.Context, id uuid.UUID) (Event, error) {
	row, err := t.q.LockEventByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("lock event: %w", err)
	}
	return toEvent(row), nil
}

func (t txRepository) UpdateEvent(ctx context.Context, id uuid.UUID, f Fields) error {
	err := t.q.UpdateEvent(ctx, db.UpdateEventParams{
		ID:                 id,
		Title:              f.Title,
		Description:        f.Description,
		Location:           f.Location,
		RehearsalStartDate: f.RehearsalStartDate.Time(),
		DressRehearsalDate: dbDate(f.DressRehearsalDate),
		PerformanceDate:    f.PerformanceDate.Time(),
		SignupDeadline:     f.SignupDeadline,
		WeekendRehearsals:  f.WeekendRehearsals,
	})
	if err != nil {
		return fmt.Errorf("update event: %w", err)
	}
	return nil
}

func (t txRepository) SetStatus(ctx context.Context, id uuid.UUID, status Status) error {
	err := t.q.SetEventStatus(ctx, db.SetEventStatusParams{ID: id, Status: db.EventStatus(status)})
	if err != nil {
		return fmt.Errorf("set event status: %w", err)
	}
	return nil
}

// FromRow converts an events row. The signup package reads events inside its
// own transaction (share lock) and uses this to get the same Event.
func FromRow(row db.Event) Event { return toEvent(row) }

func toEvent(row db.Event) Event {
	e := Event{
		ID:                 row.ID,
		Title:              row.Title,
		Description:        row.Description,
		Location:           row.Location,
		RehearsalStartDate: DateFromDB(row.RehearsalStartDate),
		PerformanceDate:    DateFromDB(row.PerformanceDate),
		// Shown in Thai time, so the JSON reads like what the manager typed.
		SignupDeadline: row.SignupDeadline.In(Bangkok),
		Status:         Status(row.Status),
		// Saturday/Sunday rehearsals allowed (urgent events).
		WeekendRehearsals: row.WeekendRehearsals,
	}
	if row.SongsPublishedAt != nil {
		t := row.SongsPublishedAt.In(Bangkok)
		e.SongsPublishedAt = &t
	}
	if row.DressRehearsalDate != nil {
		d := DateFromDB(*row.DressRehearsalDate)
		e.DressRehearsalDate = &d
	}
	return e
}

func dbDate(d *Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time()
	return &t
}

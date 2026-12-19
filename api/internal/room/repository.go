package room

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

const uniqueViolation = "23505" // rooms_name_lower_key

// Repository is the only layer of this package that talks to sqlc. Every
// write is one statement, so no transaction is needed.
type Repository struct {
	q *db.Queries
}

func NewRepository(q *db.Queries) *Repository {
	return &Repository{q: q}
}

func (r *Repository) List(ctx context.Context, includeInactive bool) ([]Room, error) {
	rows, err := r.q.ListRooms(ctx, includeInactive)
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	out := make([]Room, 0, len(rows))
	for _, row := range rows {
		out = append(out, toRoom(row))
	}
	return out, nil
}

func (r *Repository) Create(ctx context.Context, name string) (Room, error) {
	row, err := r.q.CreateRoom(ctx, name)
	if isPgError(err, uniqueViolation) {
		return Room{}, ErrNameTaken
	}
	if err != nil {
		return Room{}, fmt.Errorf("create room: %w", err)
	}
	return toRoom(row), nil
}

func (r *Repository) Update(ctx context.Context, id uuid.UUID, ch Change) (Room, error) {
	row, err := r.q.UpdateRoom(ctx, db.UpdateRoomParams{ID: id, Name: ch.Name, Active: ch.Active})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Room{}, ErrNotFound
	case isPgError(err, uniqueViolation):
		return Room{}, ErrNameTaken
	case err != nil:
		return Room{}, fmt.Errorf("update room: %w", err)
	}
	return toRoom(row), nil
}

func toRoom(row db.Room) Room {
	return Room{ID: row.ID, Name: row.Name, Active: row.Active}
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

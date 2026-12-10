package user

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	q *db.Queries
}

func NewRepository(q *db.Queries) *Repository {
	return &Repository{q: q}
}

func (r *Repository) GetMember(ctx context.Context, id uuid.UUID) (Member, error) {
	u, err := r.q.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, err
	}
	return Member{
		ID:        u.ID,
		StudentID: u.StudentID,
		Role:      auth.Role(u.Role),
		Active:    u.Status == db.UserStatusACTIVE,
		Linked:    u.GoogleSub != nil,
	}, nil
}

func (r *Repository) UnlinkGoogle(ctx context.Context, id uuid.UUID) error {
	n, err := r.q.UnlinkGoogleAccount(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound // deleted between the check and the update
	}
	return nil
}

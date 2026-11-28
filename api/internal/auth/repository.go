package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

// Repository is the only part of auth that talks to sqlc.
// It needs the pool (not just Queries) because Rotate runs in a transaction.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

func (r *Repository) Create(ctx context.Context, userID, familyID uuid.UUID, hash []byte, expiresAt time.Time) error {
	return r.q.CreateRefreshToken(ctx, db.CreateRefreshTokenParams{
		UserID:    userID,
		FamilyID:  familyID,
		TokenHash: hash,
		ExpiresAt: expiresAt,
	})
}

func (r *Repository) GetByHash(ctx context.Context, hash []byte) (refreshRecord, error) {
	row, err := r.q.GetRefreshTokenByHash(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return refreshRecord{}, errTokenNotFound
	}
	if err != nil {
		return refreshRecord{}, err
	}
	return refreshRecord{
		UserID:    row.UserID,
		FamilyID:  row.FamilyID,
		ExpiresAt: row.ExpiresAt,
		RotatedAt: row.RotatedAt,
		RevokedAt: row.RevokedAt,
	}, nil
}

func (r *Repository) Rotate(ctx context.Context, oldHash, newHash []byte, now time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after Commit is a no-op, so this is safe on every path.
	defer tx.Rollback(ctx) //nolint:errcheck

	q := r.q.WithTx(tx)

	// sqlc types @now from the nullable column it is assigned to (rotated_at), hence &now.
	old, err := q.RotateActiveRefreshToken(ctx, db.RotateActiveRefreshTokenParams{
		Now:       &now,
		TokenHash: oldHash,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return errTokenNotActive
	}
	if err != nil {
		return fmt.Errorf("rotate old token: %w", err)
	}

	if err := q.CreateRefreshToken(ctx, db.CreateRefreshTokenParams{
		UserID:    old.UserID,
		FamilyID:  old.FamilyID,
		TokenHash: newHash,
		ExpiresAt: old.ExpiresAt, // the family never outlives its first token
	}); err != nil {
		return fmt.Errorf("insert new token: %w", err)
	}

	return tx.Commit(ctx)
}

func (r *Repository) RevokeFamily(ctx context.Context, familyID uuid.UUID, now time.Time) error {
	return r.q.RevokeRefreshTokenFamily(ctx, db.RevokeRefreshTokenFamilyParams{Now: &now, FamilyID: familyID})
}

func (r *Repository) RevokeAllForUser(ctx context.Context, userID uuid.UUID, now time.Time) error {
	return r.q.RevokeUserRefreshTokens(ctx, db.RevokeUserRefreshTokensParams{Now: &now, UserID: userID})
}

func (r *Repository) DeleteExpiredForUser(ctx context.Context, userID uuid.UUID, now time.Time) error {
	return r.q.DeleteExpiredUserRefreshTokens(ctx, db.DeleteExpiredUserRefreshTokensParams{UserID: userID, Now: now})
}

func (r *Repository) GetSessionUser(ctx context.Context, id uuid.UUID) (sessionUser, error) {
	u, err := r.q.GetUserByID(ctx, id)
	if err != nil {
		return sessionUser{}, err
	}
	return sessionUser{
		ID:        u.ID,
		Role:      Role(u.Role),
		CanSignIn: u.Status == db.UserStatusACTIVE && u.PasswordHash != nil,
	}, nil
}

func (r *Repository) GetLoginUser(ctx context.Context, studentID string) (loginUser, error) {
	u, err := r.q.GetUserByStudentID(ctx, studentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return loginUser{}, errUserNotFound
	}
	if err != nil {
		return loginUser{}, err
	}
	return loginUser{
		Summary:      toUserSummary(u),
		PasswordHash: u.PasswordHash,
		Active:       u.Status == db.UserStatusACTIVE,
	}, nil
}

func (r *Repository) GetUserSummary(ctx context.Context, id uuid.UUID) (UserSummary, error) {
	u, err := r.q.GetUserByID(ctx, id)
	if err != nil {
		return UserSummary{}, err
	}
	return toUserSummary(u), nil
}

func (r *Repository) UpdatePasswordHash(ctx context.Context, id uuid.UUID, hash string) error {
	return r.q.UpdateUserPasswordHash(ctx, db.UpdateUserPasswordHashParams{PasswordHash: &hash, ID: id})
}

func toUserSummary(u db.User) UserSummary {
	return UserSummary{
		ID:        u.ID,
		StudentID: u.StudentID,
		Name:      u.Name,
		Nickname:  u.Nickname,
		Role:      Role(u.Role),
	}
}

func (r *Repository) EmailInUse(ctx context.Context, email string) (bool, error) {
	return r.q.EmailInUse(ctx, email)
}

// uniqueViolation is Postgres error 23505 (here: users_email_lower_key).
const uniqueViolation = "23505"

func (r *Repository) Activate(ctx context.Context, id uuid.UUID, email, passwordHash string) error {
	n, err := r.q.ActivateUser(ctx, db.ActivateUserParams{
		Email:        &email,
		PasswordHash: &passwordHash,
		ID:           id,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return errEmailConflict
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return errActivateNoRows
	}
	return nil
}

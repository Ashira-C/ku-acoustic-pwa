package signup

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

// Inserting: event_signups.part_id → parts. Deleting: song_assignments →
// event_signups (RESTRICT), i.e. the member still plays that part in a song.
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

func (r *Repository) Signups(ctx context.Context, eventID uuid.UUID) ([]Row, error) {
	rows, err := r.q.ListEventSignups(ctx, eventID)
	if err != nil {
		return nil, fmt.Errorf("list signups: %w", err)
	}
	out := make([]Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, Row{
			UserID:     row.UserID,
			Nickname:   row.Nickname,
			Name:       row.Name,
			Status:     string(row.UserStatus),
			PartID:     row.PartID,
			SignedUpAt: row.SignedUpAt,
		})
	}
	return out, nil
}

func (r *Repository) GetMember(ctx context.Context, id uuid.UUID) (Member, error) {
	u, err := r.q.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrMemberNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("get user: %w", err)
	}
	return withParts(ctx, r.q, u)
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

func (t txRepository) LockEvent(ctx context.Context, id uuid.UUID) (event.Event, error) {
	row, err := t.q.LockEventForSignup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return event.Event{}, event.ErrNotFound
	}
	if err != nil {
		return event.Event{}, fmt.Errorf("lock event: %w", err)
	}
	return event.FromRow(row), nil
}

func (t txRepository) LockMember(ctx context.Context, id uuid.UUID) (Member, error) {
	u, err := t.q.LockUserForSignup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrMemberNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("lock user: %w", err)
	}
	return withParts(ctx, t.q, u)
}

func (t txRepository) SignedUpParts(ctx context.Context, eventID, userID uuid.UUID) ([]uuid.UUID, error) {
	ids, err := t.q.ListMemberSignupParts(ctx, db.ListMemberSignupPartsParams{EventID: eventID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("list member signup parts: %w", err)
	}
	return ids, nil
}

func (t txRepository) ReplaceParts(ctx context.Context, eventID, userID uuid.UUID, partIDs []uuid.UUID) error {
	err := t.q.DeleteEventSignupsExcept(ctx, db.DeleteEventSignupsExceptParams{
		EventID: eventID, UserID: userID, KeepPartIds: partIDs,
	})
	if isPgError(err, foreignKeyViolation) {
		return ErrAssignedToSong
	}
	if err != nil {
		return fmt.Errorf("remove old parts: %w", err)
	}
	for _, partID := range partIDs {
		err := t.q.AddEventSignup(ctx, db.AddEventSignupParams{EventID: eventID, UserID: userID, PartID: partID})
		if isPgError(err, foreignKeyViolation) {
			return ErrUnknownPart
		}
		if err != nil {
			return fmt.Errorf("add signup: %w", err)
		}
	}
	return nil
}

func (t txRepository) Withdraw(ctx context.Context, eventID, userID uuid.UUID) error {
	err := t.q.DeleteEventSignups(ctx, db.DeleteEventSignupsParams{EventID: eventID, UserID: userID})
	if isPgError(err, foreignKeyViolation) {
		return ErrAssignedToSong
	}
	if err != nil {
		return fmt.Errorf("withdraw: %w", err)
	}
	return nil
}

func withParts(ctx context.Context, q *db.Queries, u db.User) (Member, error) {
	rows, err := q.ListUserParts(ctx, []uuid.UUID{u.ID})
	if err != nil {
		return Member{}, fmt.Errorf("list user parts: %w", err)
	}
	m := Member{ID: u.ID, Active: u.Status == db.UserStatusACTIVE, PartIDs: make([]uuid.UUID, 0, len(rows))}
	for _, row := range rows {
		m.PartIDs = append(m.PartIDs, row.PartID)
	}
	return m, nil
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

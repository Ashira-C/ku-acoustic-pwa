package user

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

// Postgres error codes this package turns into domain errors.
const (
	uniqueViolation     = "23505" // users.student_id
	foreignKeyViolation = "23503" // user_parts.part_id → parts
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

func (r *Repository) GetMember(ctx context.Context, id uuid.UUID) (Member, error) {
	u, err := r.q.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, err
	}
	members := []Member{toMember(u)}
	if err := r.attachParts(ctx, members); err != nil {
		return Member{}, err
	}
	return members[0], nil
}

func (r *Repository) ListMembers(ctx context.Context, status *Status) ([]Member, error) {
	var s *db.UserStatus
	if status != nil {
		v := db.UserStatus(*status)
		s = &v
	}
	rows, err := r.q.ListUsers(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	members := make([]Member, 0, len(rows))
	for _, u := range rows {
		members = append(members, toMember(u))
	}
	if err := r.attachParts(ctx, members); err != nil {
		return nil, err
	}
	return members, nil
}

// attachParts loads the parts of all given members in one query
// (not one query per member).
func (r *Repository) attachParts(ctx context.Context, members []Member) error {
	if len(members) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(members))
	index := make(map[uuid.UUID]int, len(members))
	for i, m := range members {
		ids[i] = m.ID
		index[m.ID] = i
	}
	rows, err := r.q.ListUserParts(ctx, ids)
	if err != nil {
		return fmt.Errorf("list user parts: %w", err)
	}
	for _, row := range rows {
		i := index[row.UserID]
		members[i].Parts = append(members[i].Parts, PartRef{ID: row.PartID, Name: row.PartName})
	}
	return nil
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

func (t txRepository) ActiveAdminIDs(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := t.q.LockActiveAdmins(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock admins: %w", err)
	}
	return ids, nil
}

func (t txRepository) LockMember(ctx context.Context, id uuid.UUID) (Member, error) {
	u, err := t.q.LockUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNotFound
	}
	if err != nil {
		return Member{}, fmt.Errorf("lock user: %w", err)
	}
	return toMember(u), nil
}

func (t txRepository) CreateMember(ctx context.Context, m NewMember) (uuid.UUID, error) {
	u, err := t.q.CreateUser(ctx, db.CreateUserParams{
		StudentID: m.StudentID,
		Name:      m.Name,
		Nickname:  m.Nickname,
		Role:      db.UserRoleMEMBER,
		Status:    db.UserStatusACTIVE,
	})
	if isPgError(err, uniqueViolation) {
		return uuid.Nil, ErrStudentIDTaken
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("create user: %w", err)
	}
	return u.ID, nil
}

func (t txRepository) UpdateProfile(ctx context.Context, id uuid.UUID, studentID, name, nickname string) error {
	n, err := t.q.UpdateUserProfile(ctx, db.UpdateUserProfileParams{
		ID:        id,
		StudentID: studentID,
		Name:      name,
		Nickname:  nickname,
	})
	if isPgError(err, uniqueViolation) {
		return ErrStudentIDTaken
	}
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	if n == 0 {
		// The row is locked, so it exists: the SQL guard refused a student ID
		// change on a linked account (the service checks this first).
		return ErrStudentIDLocked
	}
	return nil
}

func (t txRepository) ReplaceParts(ctx context.Context, id uuid.UUID, partIDs []uuid.UUID) error {
	if err := t.q.DeleteUserParts(ctx, id); err != nil {
		return fmt.Errorf("clear parts: %w", err)
	}
	for _, partID := range partIDs {
		err := t.q.AddUserPart(ctx, db.AddUserPartParams{UserID: id, PartID: partID})
		if isPgError(err, foreignKeyViolation) {
			return ErrUnknownPart
		}
		if err != nil {
			return fmt.Errorf("add part: %w", err)
		}
	}
	return nil
}

func (t txRepository) SetRole(ctx context.Context, id uuid.UUID, role auth.Role) error {
	return t.q.SetUserRole(ctx, db.SetUserRoleParams{ID: id, Role: db.UserRole(role)})
}

func (t txRepository) SetStatus(ctx context.Context, id uuid.UUID, status Status) error {
	return t.q.SetUserStatus(ctx, db.SetUserStatusParams{ID: id, Status: db.UserStatus(status)})
}

func toMember(u db.User) Member {
	return Member{
		ID:        u.ID,
		StudentID: u.StudentID,
		Name:      u.Name,
		Nickname:  u.Nickname,
		Role:      auth.Role(u.Role),
		Status:    Status(u.Status),
		Linked:    u.GoogleSub != nil,
		Parts:     []PartRef{}, // "parts": [] in JSON, never null
	}
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

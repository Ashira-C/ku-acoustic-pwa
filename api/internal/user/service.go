// Package user is member management: what managers and admins do to member
// accounts (add, edit, change role or status, unlink Google).
//
// Who may do what (decided 2026-12-13):
//   - MANAGER and ADMIN: list members, add members, edit student ID (only
//     before the member links Google), name, nickname and parts, change
//     status, appoint and remove managers
//   - ADMIN only: grant or remove ADMIN, change an admin's status, unlink Google
//   - members cannot edit their own data
package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

var (
	ErrNotFound = errors.New("user: not found")
	// ErrCannotUnlinkSelf: an admin unlinking their own Google account would
	// leave their ADMIN row claimable by anyone who types their student ID.
	ErrCannotUnlinkSelf = errors.New("user: cannot unlink your own Google account")
	// ErrCannotChangeOwnStatus: setting yourself INACTIVE/ALUMNI locks you out
	// at once; another manager has to do it.
	ErrCannotChangeOwnStatus = errors.New("user: cannot change your own status")
	ErrStudentIDTaken        = errors.New("user: student ID already belongs to another member")
	// ErrStudentIDLocked: after linking, the student ID is how the member
	// proved who they are, so it no longer changes.
	ErrStudentIDLocked = errors.New("user: student ID cannot change after the Google account is linked")
	ErrUnknownPart     = errors.New("user: unknown part")
	ErrLastAdmin       = errors.New("user: this would leave no active admin")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	GetMember(ctx context.Context, id uuid.UUID) (Member, error) // ErrNotFound if none
	ListMembers(ctx context.Context, status *Status) ([]Member, error)
	UnlinkGoogle(ctx context.Context, id uuid.UUID) error
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

// txStore is what can be done inside a transaction.
type txStore interface {
	// ActiveAdminIDs locks every active admin row until the transaction ends.
	ActiveAdminIDs(ctx context.Context) ([]uuid.UUID, error)
	// LockMember locks one member row until the transaction ends (no parts).
	LockMember(ctx context.Context, id uuid.UUID) (Member, error)
	CreateMember(ctx context.Context, m NewMember) (uuid.UUID, error)
	UpdateProfile(ctx context.Context, id uuid.UUID, studentID, name, nickname string) error
	ReplaceParts(ctx context.Context, id uuid.UUID, partIDs []uuid.UUID) error
	SetRole(ctx context.Context, id uuid.UUID, role auth.Role) error
	SetStatus(ctx context.Context, id uuid.UUID, status Status) error
}

type sessionRevoker interface {
	RevokeAll(ctx context.Context, userID uuid.UUID) error
}

type Service struct {
	store    store
	sessions sessionRevoker
	logger   *slog.Logger
}

func NewService(s store, sessions sessionRevoker, logger *slog.Logger) *Service {
	return &Service{store: s, sessions: sessions, logger: logger}
}

// requireCurrentRole loads the actor from the database instead of trusting the
// role in their access token, which can be up to 15 minutes old: an admin who
// was just demoted must not keep admin powers until the token expires.
func (s *Service) requireCurrentRole(ctx context.Context, actor auth.Principal, min auth.Role) (Member, error) {
	m, err := s.store.GetMember(ctx, actor.UserID)
	if errors.Is(err, ErrNotFound) {
		return Member{}, auth.ErrForbidden
	}
	if err != nil {
		return Member{}, fmt.Errorf("load actor: %w", err)
	}
	if !m.Active() || !m.Role.AtLeast(min) {
		return Member{}, auth.ErrForbidden
	}
	return m, nil
}

// List returns every member, or only those with the given status.
// Reads trust the role in the token (RequireRole on the route).
func (s *Service) List(ctx context.Context, status *Status) ([]Member, error) {
	if status != nil && !status.Valid() {
		return nil, invalid("status", "must be ACTIVE, INACTIVE or ALUMNI")
	}
	return s.store.ListMembers(ctx, status)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Member, error) {
	return s.store.GetMember(ctx, id)
}

// Create adds a member who then signs in with Google and links by student ID.
func (s *Service) Create(ctx context.Context, actor auth.Principal, in NewMember) (Member, error) {
	var err error
	if in.StudentID, err = cleanStudentID(in.StudentID); err != nil {
		return Member{}, err
	}
	if in.Name, err = cleanName("name", in.Name, maxNameRunes); err != nil {
		return Member{}, err
	}
	if in.Nickname, err = cleanName("nickname", in.Nickname, maxNicknameRunes); err != nil {
		return Member{}, err
	}
	if in.PartIDs, err = cleanPartIDs(in.PartIDs); err != nil {
		return Member{}, err
	}

	by, err := s.requireCurrentRole(ctx, actor, auth.RoleManager)
	if err != nil {
		return Member{}, err
	}

	var id uuid.UUID
	err = s.store.InTx(ctx, func(tx txStore) error {
		var err error
		if id, err = tx.CreateMember(ctx, in); err != nil {
			return err
		}
		return tx.ReplaceParts(ctx, id, in.PartIDs)
	})
	if err != nil {
		return Member{}, err
	}

	s.logger.InfoContext(ctx, "member added",
		slog.String("by_user_id", by.ID.String()),
		slog.String("by_student_id", by.StudentID),
		slog.String("user_id", id.String()),
		slog.String("student_id", in.StudentID),
	)
	return s.store.GetMember(ctx, id)
}

// UpdateProfile changes student ID, name, nickname and/or parts.
func (s *Service) UpdateProfile(ctx context.Context, actor auth.Principal, id uuid.UUID, ch ProfileChange) (Member, error) {
	if ch.empty() {
		return Member{}, invalid("body", "nothing to change")
	}
	var err error
	if ch.StudentID != nil {
		v, err := cleanStudentID(*ch.StudentID)
		if err != nil {
			return Member{}, err
		}
		ch.StudentID = &v
	}
	if ch.Name != nil {
		v, err := cleanName("name", *ch.Name, maxNameRunes)
		if err != nil {
			return Member{}, err
		}
		ch.Name = &v
	}
	if ch.Nickname != nil {
		v, err := cleanName("nickname", *ch.Nickname, maxNicknameRunes)
		if err != nil {
			return Member{}, err
		}
		ch.Nickname = &v
	}
	if ch.PartIDs != nil {
		v, err := cleanPartIDs(*ch.PartIDs)
		if err != nil {
			return Member{}, err
		}
		ch.PartIDs = &v
	}

	by, err := s.requireCurrentRole(ctx, actor, auth.RoleManager)
	if err != nil {
		return Member{}, err
	}

	var before Member
	err = s.store.InTx(ctx, func(tx txStore) error {
		t, err := tx.LockMember(ctx, id)
		if err != nil {
			return err
		}
		before = t

		studentID, name, nickname := t.StudentID, t.Name, t.Nickname
		if ch.StudentID != nil {
			if *ch.StudentID != t.StudentID && t.Linked {
				return ErrStudentIDLocked
			}
			studentID = *ch.StudentID
		}
		if ch.Name != nil {
			name = *ch.Name
		}
		if ch.Nickname != nil {
			nickname = *ch.Nickname
		}
		if err := tx.UpdateProfile(ctx, id, studentID, name, nickname); err != nil {
			return err
		}
		if ch.PartIDs != nil {
			return tx.ReplaceParts(ctx, id, *ch.PartIDs)
		}
		return nil
	})
	if err != nil {
		return Member{}, err
	}

	attrs := []any{
		slog.String("by_user_id", by.ID.String()),
		slog.String("by_student_id", by.StudentID),
		slog.String("user_id", id.String()),
		slog.String("student_id", before.StudentID),
	}
	if ch.StudentID != nil && *ch.StudentID != before.StudentID {
		attrs = append(attrs, slog.String("new_student_id", *ch.StudentID))
	}
	s.logger.InfoContext(ctx, "member profile updated", attrs...)
	return s.store.GetMember(ctx, id)
}

// ChangeRole applies auth.CheckRoleChange with the actor's current role and
// never leaves the club without an active admin.
func (s *Service) ChangeRole(ctx context.Context, actor auth.Principal, id uuid.UUID, role auth.Role) (Member, error) {
	if !role.Valid() {
		return Member{}, invalid("role", "must be MEMBER, MANAGER or ADMIN")
	}
	by, err := s.requireCurrentRole(ctx, actor, auth.RoleManager)
	if err != nil {
		return Member{}, err
	}

	var before Member
	err = s.store.InTx(ctx, func(tx txStore) error {
		// Admin rows first, then the member: every role/status change locks
		// in the same order, so two of them can never deadlock.
		admins, err := tx.ActiveAdminIDs(ctx)
		if err != nil {
			return err
		}
		t, err := tx.LockMember(ctx, id)
		if err != nil {
			return err
		}
		before = t

		if err := auth.CheckRoleChange(by.Role, t.Role, role); err != nil {
			return err
		}
		if t.Role == role {
			return nil
		}
		if t.Role == auth.RoleAdmin && t.Active() && !hasOtherID(admins, t.ID) {
			return ErrLastAdmin
		}
		return tx.SetRole(ctx, id, role)
	})
	if err != nil {
		return Member{}, err
	}

	// No session is revoked: the new role reaches the token at the next
	// refresh (15 min at most), and actions that change accounts or roles
	// already re-check the role in the database.
	if before.Role != role {
		s.logger.InfoContext(ctx, "member role changed",
			slog.String("by_user_id", by.ID.String()),
			slog.String("by_student_id", by.StudentID),
			slog.String("user_id", id.String()),
			slog.String("student_id", before.StudentID),
			slog.String("from", string(before.Role)),
			slog.String("to", string(role)),
		)
	}
	return s.store.GetMember(ctx, id)
}

// ChangeStatus is the soft delete: INACTIVE or ALUMNI members cannot sign in,
// and their sessions end at once. Setting ACTIVE again lets them back in with
// the same linked Google account.
func (s *Service) ChangeStatus(ctx context.Context, actor auth.Principal, id uuid.UUID, status Status) (Member, error) {
	if !status.Valid() {
		return Member{}, invalid("status", "must be ACTIVE, INACTIVE or ALUMNI")
	}
	if actor.UserID == id {
		return Member{}, ErrCannotChangeOwnStatus
	}
	by, err := s.requireCurrentRole(ctx, actor, auth.RoleManager)
	if err != nil {
		return Member{}, err
	}

	var before Member
	err = s.store.InTx(ctx, func(tx txStore) error {
		admins, err := tx.ActiveAdminIDs(ctx) // same lock order as ChangeRole
		if err != nil {
			return err
		}
		t, err := tx.LockMember(ctx, id)
		if err != nil {
			return err
		}
		before = t

		// A manager must not be able to switch off the admin.
		if t.Role == auth.RoleAdmin && by.Role != auth.RoleAdmin {
			return auth.ErrForbidden
		}
		if t.Status == status {
			return nil
		}
		if t.Role == auth.RoleAdmin && t.Active() && !hasOtherID(admins, t.ID) {
			return ErrLastAdmin
		}
		return tx.SetStatus(ctx, id, status)
	})
	if err != nil {
		return Member{}, err
	}

	if before.Status != status {
		s.logger.InfoContext(ctx, "member status changed",
			slog.String("by_user_id", by.ID.String()),
			slog.String("by_student_id", by.StudentID),
			slog.String("user_id", id.String()),
			slog.String("student_id", before.StudentID),
			slog.String("from", string(before.Status)),
			slog.String("to", string(status)),
		)
	}
	if before.Active() && status != StatusActive {
		// The change is already saved. If this fails, the member's sessions
		// still end at their next refresh, which only works for ACTIVE members,
		// so log it instead of failing a request that did its job.
		if err := s.sessions.RevokeAll(ctx, id); err != nil {
			s.logger.WarnContext(ctx, "revoke sessions after status change failed",
				slog.String("user_id", id.String()),
				slog.String("err", err.Error()),
			)
		}
	}
	return s.store.GetMember(ctx, id)
}

func hasOtherID(ids []uuid.UUID, self uuid.UUID) bool {
	for _, id := range ids {
		if id != self {
			return true
		}
	}
	return false
}

// UnlinkGoogle removes the Google account from a member (ADMIN only), for
// when someone else linked it by typing the member's student ID. The real
// owner then signs in with Google and links again.
//
// Until they do, anyone with a @ku.th account could claim the row again, so
// the admin should tell the owner to re-link right away. The email whitelist
// planned for later closes this gap.
func (s *Service) UnlinkGoogle(ctx context.Context, actor auth.Principal, targetID uuid.UUID) error {
	if actor.UserID == targetID {
		return ErrCannotUnlinkSelf
	}
	admin, err := s.requireCurrentRole(ctx, actor, auth.RoleAdmin)
	if err != nil {
		return err
	}

	target, err := s.store.GetMember(ctx, targetID)
	if err != nil {
		return err // ErrNotFound or a real error
	}

	if err := s.store.UnlinkGoogle(ctx, targetID); err != nil {
		return fmt.Errorf("unlink google: %w", err)
	}
	// Even if this call failed, the old sessions would still die at their next
	// refresh, because a member without a linked Google account cannot refresh.
	if err := s.sessions.RevokeAll(ctx, targetID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	s.logger.InfoContext(ctx, "google account unlinked",
		slog.String("by_user_id", admin.ID.String()),
		slog.String("by_student_id", admin.StudentID),
		slog.String("user_id", target.ID.String()),
		slog.String("student_id", target.StudentID),
		slog.Bool("was_linked", target.Linked),
	)
	return nil
}

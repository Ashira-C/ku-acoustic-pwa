// Package user is member management: what managers and admins do to
// member accounts (more endpoints arrive with the member-management task).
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
)

// Member is what this package needs to know about an account.
type Member struct {
	ID        uuid.UUID
	StudentID string
	Role      auth.Role
	Active    bool
	Linked    bool
}

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	GetMember(ctx context.Context, id uuid.UUID) (Member, error) // ErrNotFound if none
	UnlinkGoogle(ctx context.Context, id uuid.UUID) error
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
	if !m.Active || !m.Role.AtLeast(min) {
		return Member{}, auth.ErrForbidden
	}
	return m, nil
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

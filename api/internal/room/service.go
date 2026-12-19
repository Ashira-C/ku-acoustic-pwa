// Package room is the club's rehearsal rooms.
//
// Rules (decided 2026-12-15):
//   - every signed-in member sees the active rooms (schedules show them)
//   - MANAGER and ADMIN may also list inactive rooms
//   - only the ADMIN adds, renames, deactivates and reactivates rooms
//   - rooms are never deleted, only made inactive
//   - room names are unique, ignoring upper/lower case
//
// Writes trust the role in the access token: rooms change nobody's
// account or rights.
package room

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

var (
	ErrNotFound  = errors.New("room: not found")
	ErrNameTaken = errors.New("room: name already used")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	List(ctx context.Context, includeInactive bool) ([]Room, error)
	Create(ctx context.Context, name string) (Room, error)             // ErrNameTaken
	Update(ctx context.Context, id uuid.UUID, ch Change) (Room, error) // ErrNotFound, ErrNameTaken
}

type Service struct {
	store  store
	logger *slog.Logger
}

func NewService(s store, logger *slog.Logger) *Service {
	return &Service{store: s, logger: logger}
}

// List returns the active rooms, or all rooms (management team only).
func (s *Service) List(ctx context.Context, actor auth.Principal, includeInactive bool) ([]Room, error) {
	if includeInactive && !actor.Role.AtLeast(auth.RoleManager) {
		return nil, auth.ErrForbidden
	}
	return s.store.List(ctx, includeInactive)
}

func (s *Service) Create(ctx context.Context, actor auth.Principal, rawName string) (Room, error) {
	if !actor.Role.AtLeast(auth.RoleAdmin) {
		return Room{}, auth.ErrForbidden
	}
	name, err := parseName(rawName)
	if err != nil {
		return Room{}, err
	}
	r, err := s.store.Create(ctx, name)
	if err != nil {
		return Room{}, err
	}
	s.logger.InfoContext(ctx, "room created",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("room_id", r.ID.String()),
		slog.String("name", r.Name),
	)
	return r, nil
}

// Update renames a room and/or makes it inactive or active again.
func (s *Service) Update(ctx context.Context, actor auth.Principal, id uuid.UUID, ch Change) (Room, error) {
	if !actor.Role.AtLeast(auth.RoleAdmin) {
		return Room{}, auth.ErrForbidden
	}
	if ch.Name == nil && ch.Active == nil {
		return Room{}, invalid("body", "nothing to change")
	}
	if ch.Name != nil {
		name, err := parseName(*ch.Name)
		if err != nil {
			return Room{}, err
		}
		ch.Name = &name
	}
	r, err := s.store.Update(ctx, id, ch)
	if err != nil {
		return Room{}, err
	}
	s.logger.InfoContext(ctx, "room updated",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("room_id", r.ID.String()),
		slog.String("name", r.Name),
		slog.Bool("active", r.Active),
	)
	return r, nil
}

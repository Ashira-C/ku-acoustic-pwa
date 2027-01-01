// Package notification is the mailbox of each member (Phase 7).
//
// Rules:
//   - a member sees and marks only their own notifications, whatever their
//     role; someone else's does not exist for them
//   - nobody writes one by hand: they come from what happens in the app
//     (an event is cancelled, the weekly schedule job runs)
//   - they are kept, not deleted; reading one only sets its time
package notification

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

var ErrNotFound = errors.New("notification: not found")

const pageSize = 20

// store is defined here, by the consumer, so tests can pass a fake. Every
// method takes the owner, so no query can reach another member's inbox.
type store interface {
	// List returns up to limit notifications older than before (nil = newest).
	List(ctx context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]Notification, error)
	CountUnread(ctx context.Context, userID uuid.UUID) (int, error)
	MarkRead(ctx context.Context, userID, id uuid.UUID) error // ErrNotFound if none
	MarkReadUpTo(ctx context.Context, userID, upTo uuid.UUID) error
}

type Service struct {
	store store
}

func NewService(s store) *Service { return &Service{store: s} }

// List returns one page of the caller's inbox.
func (s *Service) List(ctx context.Context, actor auth.Principal, before *uuid.UUID) (Page, error) {
	// One more than a page tells whether there is another one.
	items, err := s.store.List(ctx, actor.UserID, before, pageSize+1)
	if err != nil {
		return Page{}, err
	}
	unread, err := s.store.CountUnread(ctx, actor.UserID)
	if err != nil {
		return Page{}, err
	}
	p := Page{Notifications: items, UnreadCount: unread}
	if len(items) > pageSize {
		p.Notifications = items[:pageSize]
		last := p.Notifications[pageSize-1].ID
		p.NextBefore = &last
	}
	return p, nil
}

func (s *Service) Unread(ctx context.Context, actor auth.Principal) (Unread, error) {
	n, err := s.store.CountUnread(ctx, actor.UserID)
	if err != nil {
		return Unread{}, err
	}
	return Unread{UnreadCount: n}, nil
}

// MarkRead marks one notification; doing it again changes nothing.
func (s *Service) MarkRead(ctx context.Context, actor auth.Principal, id uuid.UUID) (Unread, error) {
	if err := s.store.MarkRead(ctx, actor.UserID, id); err != nil {
		return Unread{}, err
	}
	return s.Unread(ctx, actor)
}

// MarkAllRead marks everything up to upTo, the newest one the caller has on
// screen: what arrived after that has not been seen, so it stays unread.
func (s *Service) MarkAllRead(ctx context.Context, actor auth.Principal, upTo uuid.UUID) (Unread, error) {
	if err := s.store.MarkReadUpTo(ctx, actor.UserID, upTo); err != nil {
		return Unread{}, err
	}
	return s.Unread(ctx, actor)
}

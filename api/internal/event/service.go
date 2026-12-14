// Package event is club events: what members see and what the management
// team creates, edits and cancels.
//
// Who may do what (decided 2026-12-13):
//   - every signed-in member: list and view active events
//   - MANAGER and ADMIN: create and edit events, cancel and restore them,
//     and see cancelled events
//
// Writes trust the role in the access token (RequireRole on the route). Unlike
// member management, editing an event changes nobody's account or rights, so
// a role up to 15 minutes old is acceptable.
package event

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

var (
	ErrNotFound = errors.New("event: not found")
	// ErrCancelled: a cancelled event is hidden from members, so it is not
	// edited until a manager restores it.
	ErrCancelled = errors.New("event: event is cancelled")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	ListEvents(ctx context.Context, status Status) ([]Event, error)
	GetEvent(ctx context.Context, id uuid.UUID) (Event, error) // ErrNotFound if none
	CreateEvent(ctx context.Context, f Fields) (Event, error)
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

type txStore interface {
	// LockEvent locks the event row until the transaction ends.
	LockEvent(ctx context.Context, id uuid.UUID) (Event, error)
	UpdateEvent(ctx context.Context, id uuid.UUID, f Fields) error
	SetStatus(ctx context.Context, id uuid.UUID, status Status) error
}

type Service struct {
	store  store
	now    func() time.Time
	logger *slog.Logger
}

func NewService(s store, logger *slog.Logger) *Service {
	return &Service{store: s, now: time.Now, logger: logger}
}

func canSeeCancelled(actor auth.Principal) bool { return actor.Role.AtLeast(auth.RoleManager) }

// List returns active events, or cancelled ones (managers only, so they can
// restore an event cancelled by mistake).
func (s *Service) List(ctx context.Context, actor auth.Principal, status *Status) ([]Event, error) {
	want := StatusActive
	if status != nil {
		if !status.Valid() {
			return nil, invalid("status", "must be ACTIVE or CANCELLED")
		}
		if *status == StatusCancelled && !canSeeCancelled(actor) {
			return nil, auth.ErrForbidden
		}
		want = *status
	}
	events, err := s.store.ListEvents(ctx, want)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for i := range events {
		events[i].SignupOpen = events[i].OpenForSignup(now)
	}
	return events, nil
}

// Get returns one event. To members a cancelled event does not exist.
func (s *Service) Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (Event, error) {
	e, err := s.store.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	if e.Cancelled() && !canSeeCancelled(actor) {
		return Event{}, ErrNotFound
	}
	e.SignupOpen = e.OpenForSignup(s.now())
	return e, nil
}

func (s *Service) Create(ctx context.Context, actor auth.Principal, in Input) (Event, error) {
	f, err := in.parse()
	if err != nil {
		return Event{}, err
	}
	if err := f.checkDates(); err != nil {
		return Event{}, err
	}
	// Only when creating: an event born closed is almost surely a typo. Edits
	// may set a past deadline, because that is how sign-up is closed early.
	now := s.now()
	if !f.SignupDeadline.After(now) {
		return Event{}, invalid("signup_deadline", "must be in the future")
	}

	e, err := s.store.CreateEvent(ctx, f)
	if err != nil {
		return Event{}, err
	}
	s.logger.InfoContext(ctx, "event created",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("event_id", e.ID.String()),
		slog.String("title", e.Title),
	)
	e.SignupOpen = e.OpenForSignup(now)
	return e, nil
}

// Update changes some details of an active event. The date rules are checked
// on the final values inside the transaction, against the locked row.
func (s *Service) Update(ctx context.Context, actor auth.Principal, id uuid.UUID, ch Change) (Event, error) {
	if ch.empty() {
		return Event{}, invalid("body", "nothing to change")
	}
	p, err := ch.parse()
	if err != nil {
		return Event{}, err
	}

	err = s.store.InTx(ctx, func(tx txStore) error {
		cur, err := tx.LockEvent(ctx, id)
		if err != nil {
			return err
		}
		if cur.Cancelled() {
			return ErrCancelled
		}
		f := p.applyTo(cur.fields())
		if err := f.checkDates(); err != nil {
			return err
		}
		return tx.UpdateEvent(ctx, id, f)
	})
	if err != nil {
		return Event{}, err
	}

	s.logger.InfoContext(ctx, "event updated",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("event_id", id.String()),
		slog.Any("fields", ch.names()),
	)
	return s.Get(ctx, actor, id)
}

// ChangeStatus cancels (soft) or restores an event. Sending the current
// status again does nothing, so a retried request is safe.
func (s *Service) ChangeStatus(ctx context.Context, actor auth.Principal, id uuid.UUID, status Status) (Event, error) {
	if !status.Valid() {
		return Event{}, invalid("status", "must be ACTIVE or CANCELLED")
	}

	changed := false
	err := s.store.InTx(ctx, func(tx txStore) error {
		cur, err := tx.LockEvent(ctx, id)
		if err != nil {
			return err
		}
		if cur.Status == status {
			return nil
		}
		changed = true
		return tx.SetStatus(ctx, id, status)
	})
	if err != nil {
		return Event{}, err
	}

	if changed {
		msg := "event restored"
		if status == StatusCancelled {
			// Phase 7: notify members who signed up or were assigned to songs.
			msg = "event cancelled"
		}
		s.logger.InfoContext(ctx, msg,
			slog.String("by_user_id", actor.UserID.String()),
			slog.String("event_id", id.String()),
		)
	}
	return s.Get(ctx, actor, id)
}

// names lists the fields a change touches, for the log line.
func (c Change) names() []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(c.Title != nil, "title")
	add(c.Description != nil, "description")
	add(c.Location != nil, "location")
	add(c.RehearsalStartDate != nil, "rehearsal_start_date")
	add(c.DressRehearsalDate != nil, "dress_rehearsal_date")
	add(c.PerformanceDate != nil, "performance_date")
	add(c.SignupDeadline != nil, "signup_deadline")
	add(c.WeekendRehearsals != nil, "weekend_rehearsals")
	return out
}

// Package signup is event sign-ups: members put their name down for an event
// in one or more of their parts, and the management team sees the list grouped
// by part. Who plays which song is decided later by the team (Phase 4).
//
// Rules (decided 2026-12-13):
//   - every signed-in member sees the list of an event they can see
//   - a member signs up, changes parts or withdraws only while sign-up is open,
//     and only with parts from their profile (a part they already signed up
//     for may be kept after it leaves the profile)
//   - MANAGER and ADMIN add, change or remove anyone's sign-up at any time,
//     with any part (e.g. a guitarist helping on percussion)
//   - nobody changes sign-ups of a cancelled event
//   - sign-ups stay when a member leaves the club or loses a part
package signup

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

var (
	ErrSignupClosed     = errors.New("signup: sign-up is closed")
	ErrPartNotInProfile = errors.New("signup: part is not in the member's profile")
	ErrUnknownPart      = errors.New("signup: unknown part")
	ErrMemberNotFound   = errors.New("signup: member not found")
	// ErrMemberInactive: INACTIVE and ALUMNI members do not take part in new
	// sign-ups (their old sign-ups stay).
	ErrMemberInactive = errors.New("signup: member is not active")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	Parts(ctx context.Context) ([]Part, error)
	Signups(ctx context.Context, eventID uuid.UUID) ([]Row, error)
	GetMember(ctx context.Context, id uuid.UUID) (Member, error) // ErrMemberNotFound if none
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

type txStore interface {
	// LockEvent share-locks the event (event.ErrNotFound if none).
	LockEvent(ctx context.Context, id uuid.UUID) (event.Event, error)
	// LockMember share-locks the member (ErrMemberNotFound if none).
	LockMember(ctx context.Context, id uuid.UUID) (Member, error)
	SignedUpParts(ctx context.Context, eventID, userID uuid.UUID) ([]uuid.UUID, error)
	// ReplaceParts makes partIDs the member's sign-ups for the event, keeping
	// signed_up_at of parts that stay (ErrUnknownPart if a part does not exist).
	ReplaceParts(ctx context.Context, eventID, userID uuid.UUID, partIDs []uuid.UUID) error
	Withdraw(ctx context.Context, eventID, userID uuid.UUID) error
}

// events gives the event as the caller may see it: cancelled events do not
// exist for members, and SignupOpen is filled in.
type events interface {
	Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error)
}

type Service struct {
	store  store
	events events
	now    func() time.Time
	logger *slog.Logger
}

func NewService(s store, ev events, logger *slog.Logger) *Service {
	return &Service{store: s, events: ev, now: time.Now, logger: logger}
}

func isManager(actor auth.Principal) bool { return actor.Role.AtLeast(auth.RoleManager) }

// List returns the sign-ups of an event, grouped by part, plus what the
// caller needs for the sign-up form.
func (s *Service) List(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error) {
	e, err := s.events.Get(ctx, actor, eventID)
	if err != nil {
		return List{}, err
	}
	parts, err := s.store.Parts(ctx)
	if err != nil {
		return List{}, err
	}
	rows, err := s.store.Signups(ctx, eventID)
	if err != nil {
		return List{}, err
	}
	me, err := s.store.GetMember(ctx, actor.UserID)
	if errors.Is(err, ErrMemberNotFound) {
		me = Member{ID: actor.UserID} // nothing to choose; the list still shows
	} else if err != nil {
		return List{}, err
	}
	return buildList(e.ID, e.SignupOpen, parts, rows, me), nil
}

// checkEvent: a cancelled event does not exist for members; for managers it
// cannot be changed until restored.
func checkEvent(actor auth.Principal, e event.Event) error {
	if !e.Cancelled() {
		return nil
	}
	if isManager(actor) {
		return event.ErrCancelled
	}
	return event.ErrNotFound
}

// SignUp sets the caller's own parts for the event (sign up, or change parts).
func (s *Service) SignUp(ctx context.Context, actor auth.Principal, eventID uuid.UUID, partIDs []uuid.UUID) (List, error) {
	partIDs, err := cleanPartIDs(partIDs)
	if err != nil {
		return List{}, err
	}
	err = s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.LockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := checkEvent(actor, e); err != nil {
			return err
		}
		if !e.OpenForSignup(s.now()) {
			return ErrSignupClosed
		}
		m, err := tx.LockMember(ctx, actor.UserID)
		if errors.Is(err, ErrMemberNotFound) {
			return auth.ErrForbidden // the token outlived the account
		}
		if err != nil {
			return err
		}
		if !m.Active {
			return ErrMemberInactive // the token is up to 15 minutes old
		}
		current, err := tx.SignedUpParts(ctx, eventID, m.ID)
		if err != nil {
			return err
		}
		allowed := make(map[uuid.UUID]bool, len(m.PartIDs)+len(current))
		for _, id := range m.PartIDs {
			allowed[id] = true
		}
		for _, id := range current {
			allowed[id] = true
		}
		for _, id := range partIDs {
			if !allowed[id] {
				return ErrPartNotInProfile
			}
		}
		return tx.ReplaceParts(ctx, eventID, m.ID, partIDs)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "event signup saved",
		slog.String("user_id", actor.UserID.String()),
		slog.String("event_id", eventID.String()),
		slog.Int("parts", len(partIDs)),
	)
	return s.List(ctx, actor, eventID)
}

// Withdraw removes the caller's own sign-up while sign-up is open. Withdrawing
// when not signed up does nothing, so a retried request is safe.
func (s *Service) Withdraw(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error) {
	err := s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.LockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := checkEvent(actor, e); err != nil {
			return err
		}
		if !e.OpenForSignup(s.now()) {
			return ErrSignupClosed // after closing, ask the management team
		}
		return tx.Withdraw(ctx, eventID, actor.UserID)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "event signup withdrawn",
		slog.String("user_id", actor.UserID.String()),
		slog.String("event_id", eventID.String()),
	)
	return s.List(ctx, actor, eventID)
}

// SetFor sets a member's parts for the event on their behalf (management
// team), at any time and with any part.
func (s *Service) SetFor(ctx context.Context, actor auth.Principal, eventID, userID uuid.UUID, partIDs []uuid.UUID) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	partIDs, err := cleanPartIDs(partIDs)
	if err != nil {
		return List{}, err
	}
	err = s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.LockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := checkEvent(actor, e); err != nil {
			return err
		}
		m, err := tx.LockMember(ctx, userID)
		if err != nil {
			return err
		}
		if !m.Active {
			return ErrMemberInactive
		}
		return tx.ReplaceParts(ctx, eventID, userID, partIDs)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "event signup saved by management",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("user_id", userID.String()),
		slog.String("event_id", eventID.String()),
		slog.Int("parts", len(partIDs)),
	)
	return s.List(ctx, actor, eventID)
}

// RemoveFor removes a member's sign-up on their behalf (management team), at
// any time — also for members who have left the club.
func (s *Service) RemoveFor(ctx context.Context, actor auth.Principal, eventID, userID uuid.UUID) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	err := s.store.InTx(ctx, func(tx txStore) error {
		e, err := tx.LockEvent(ctx, eventID)
		if err != nil {
			return err
		}
		if err := checkEvent(actor, e); err != nil {
			return err
		}
		return tx.Withdraw(ctx, eventID, userID)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "event signup removed by management",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("user_id", userID.String()),
		slog.String("event_id", eventID.String()),
	)
	return s.List(ctx, actor, eventID)
}

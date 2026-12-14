// Package signup is event sign-ups: members put their name down for an event
// in one or more of their parts, and the management team sees the list grouped
// by part. Who plays which song is decided later by the team (Phase 4).
//
// Rules (decided 2026-12-13):
//   - every signed-in member sees the list of an event they can see
//   - members never choose parts: a member's parts are set by the management
//     team in their profile, and signing up copies those parts
//   - a member signs up or withdraws only while sign-up is open
//   - MANAGER and ADMIN add, change or remove anyone's sign-up at any time;
//     by default with the member's profile parts, or with any parts they pick
//     (e.g. a guitarist helping on percussion for this event)
//   - nobody changes sign-ups of a cancelled event
//   - sign-ups stay when a member leaves the club or loses a part
//   - a sign-up (or one of its parts) cannot be removed while the member plays
//     that part in a song of the event (Phase 4)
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
	ErrSignupClosed = errors.New("signup: sign-up is closed")
	// ErrNoParts: a member without parts in their profile cannot be listed
	// under any part; the management team adds the part first.
	ErrNoParts        = errors.New("signup: member has no parts in their profile")
	ErrUnknownPart    = errors.New("signup: unknown part")
	ErrMemberNotFound = errors.New("signup: member not found")
	// ErrMemberInactive: INACTIVE and ALUMNI members do not take part in new
	// sign-ups (their old sign-ups stay).
	ErrMemberInactive = errors.New("signup: member is not active")
	// ErrAssignedToSong: the member still plays that part in one of the
	// event's songs; the management team takes them off the song first
	// (song_assignments has a RESTRICT foreign key to event_signups).
	ErrAssignedToSong = errors.New("signup: member is assigned to a song in that part")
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
	// signed_up_at of parts that stay (ErrUnknownPart if a part does not exist,
	// ErrAssignedToSong if a removed part is played in a song).
	ReplaceParts(ctx context.Context, eventID, userID uuid.UUID, partIDs []uuid.UUID) error
	// Withdraw removes all of the member's sign-ups for the event
	// (ErrAssignedToSong if they play in one of its songs).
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

// SignUp puts the caller's name down with the parts in their profile. Signing
// up again does nothing (it never undoes parts the management team set), so a
// retried request is safe.
func (s *Service) SignUp(ctx context.Context, actor auth.Principal, eventID uuid.UUID) (List, error) {
	var parts []uuid.UUID
	err := s.store.InTx(ctx, func(tx txStore) error {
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
		if len(current) > 0 {
			return nil // already signed up
		}
		if len(m.PartIDs) == 0 {
			return ErrNoParts
		}
		parts = m.PartIDs
		return tx.ReplaceParts(ctx, eventID, m.ID, parts)
	})
	if err != nil {
		return List{}, err
	}
	if parts != nil {
		s.logger.InfoContext(ctx, "event signup saved",
			slog.String("user_id", actor.UserID.String()),
			slog.String("event_id", eventID.String()),
			slog.Int("parts", len(parts)),
		)
	}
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

// SetFor signs a member up on their behalf (management team), at any time.
// partIDs nil means "the parts in their profile"; otherwise any parts may be
// given for this event only, without touching the profile.
func (s *Service) SetFor(ctx context.Context, actor auth.Principal, eventID, userID uuid.UUID, partIDs *[]uuid.UUID) (List, error) {
	if !isManager(actor) {
		return List{}, auth.ErrForbidden
	}
	var chosen []uuid.UUID
	if partIDs != nil {
		var err error
		if chosen, err = cleanPartIDs(*partIDs); err != nil {
			return List{}, err
		}
	}
	err := s.store.InTx(ctx, func(tx txStore) error {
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
		if chosen == nil {
			if len(m.PartIDs) == 0 {
				return ErrNoParts
			}
			chosen = m.PartIDs
		}
		return tx.ReplaceParts(ctx, eventID, userID, chosen)
	})
	if err != nil {
		return List{}, err
	}
	s.logger.InfoContext(ctx, "event signup saved by management",
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("user_id", userID.String()),
		slog.String("event_id", eventID.String()),
		slog.Int("parts", len(chosen)),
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

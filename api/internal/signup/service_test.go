package signup

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Club parts the fake database knows, in display order.
var (
	vocal  = Part{ID: uuid.New(), Name: "Vocal"}
	guitar = Part{ID: uuid.New(), Name: "Guitar"}
	perc   = Part{ID: uuid.New(), Name: "Percussion"}
	parts  = []Part{vocal, guitar, perc}
)

type key struct{ event, user, part uuid.UUID }

// fakeStore is an in-memory store. InTx restores a snapshot when fn fails,
// like a real rollback.
type fakeStore struct {
	events  map[uuid.UUID]event.Event
	members map[uuid.UUID]Member
	signups map[key]time.Time
	clock   time.Time // signed_up_at of new rows, one second apart
}

func (f *fakeStore) Parts(context.Context) ([]Part, error) { return parts, nil }

func (f *fakeStore) Signups(_ context.Context, eventID uuid.UUID) ([]Row, error) {
	var rows []Row
	for k, at := range f.signups {
		if k.event == eventID {
			rows = append(rows, Row{UserID: k.user, Nickname: "n", Name: "N", Status: "ACTIVE", PartID: k.part, SignedUpAt: at})
		}
	}
	slices.SortFunc(rows, func(a, b Row) int { return a.SignedUpAt.Compare(b.SignedUpAt) })
	return rows, nil
}

func (f *fakeStore) GetMember(_ context.Context, id uuid.UUID) (Member, error) {
	m, ok := f.members[id]
	if !ok {
		return Member{}, ErrMemberNotFound
	}
	return m, nil
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	snapshot := make(map[key]time.Time, len(f.signups))
	for k, v := range f.signups {
		snapshot[k] = v
	}
	if err := fn(f); err != nil {
		f.signups = snapshot
		return err
	}
	return nil
}

func (f *fakeStore) LockEvent(_ context.Context, id uuid.UUID) (event.Event, error) {
	e, ok := f.events[id]
	if !ok {
		return event.Event{}, event.ErrNotFound
	}
	return e, nil
}

func (f *fakeStore) LockMember(ctx context.Context, id uuid.UUID) (Member, error) {
	return f.GetMember(ctx, id)
}

func (f *fakeStore) SignedUpParts(_ context.Context, eventID, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for k := range f.signups {
		if k.event == eventID && k.user == userID {
			ids = append(ids, k.part)
		}
	}
	return ids, nil
}

func (f *fakeStore) ReplaceParts(_ context.Context, eventID, userID uuid.UUID, partIDs []uuid.UUID) error {
	for k := range f.signups {
		if k.event == eventID && k.user == userID && !slices.Contains(partIDs, k.part) {
			delete(f.signups, k)
		}
	}
	for _, p := range partIDs {
		if !slices.ContainsFunc(parts, func(x Part) bool { return x.ID == p }) {
			return ErrUnknownPart
		}
		k := key{eventID, userID, p}
		if _, ok := f.signups[k]; !ok {
			f.clock = f.clock.Add(time.Second)
			f.signups[k] = f.clock
		}
	}
	return nil
}

func (f *fakeStore) Withdraw(_ context.Context, eventID, userID uuid.UUID) error {
	for k := range f.signups {
		if k.event == eventID && k.user == userID {
			delete(f.signups, k)
		}
	}
	return nil
}

// fakeEvents mimics event.Service.Get: cancelled events are hidden from members.
type fakeEvents struct {
	store *fakeStore
	now   func() time.Time
}

func (f fakeEvents) Get(_ context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error) {
	e, ok := f.store.events[id]
	if !ok || (e.Cancelled() && !actor.Role.AtLeast(auth.RoleManager)) {
		return event.Event{}, event.ErrNotFound
	}
	e.SignupOpen = e.OpenForSignup(f.now())
	return e, nil
}

var (
	ctx = context.Background()
	now = time.Date(2027, 1, 1, 12, 0, 0, 0, event.Bangkok)
)

type env struct {
	svc     *Service
	store   *fakeStore
	ev      event.Event // open until 10 Jan
	singer  auth.Principal
	manager auth.Principal
}

func newEnv() *env {
	ev := event.Event{ID: uuid.New(), Status: event.StatusActive,
		SignupDeadline: time.Date(2027, 1, 10, 23, 59, 0, 0, event.Bangkok)}
	singer := auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager := auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}

	st := &fakeStore{
		events: map[uuid.UUID]event.Event{ev.ID: ev},
		members: map[uuid.UUID]Member{
			singer.UserID:  {ID: singer.UserID, Active: true, PartIDs: []uuid.UUID{vocal.ID, guitar.ID}},
			manager.UserID: {ID: manager.UserID, Active: true, PartIDs: []uuid.UUID{guitar.ID}},
		},
		signups: map[key]time.Time{},
		clock:   now,
	}
	clock := func() time.Time { return now }
	svc := NewService(st, fakeEvents{store: st, now: clock}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = clock
	return &env{svc: svc, store: st, ev: ev, singer: singer, manager: manager}
}

func (e *env) close() { // move the clock past the deadline
	e.svc.now = func() time.Time { return e.ev.SignupDeadline }
}

func (e *env) cancel() {
	ev := e.store.events[e.ev.ID]
	ev.Status = event.StatusCancelled
	e.store.events[e.ev.ID] = ev
}

func group(l List, p Part) []uuid.UUID {
	for _, g := range l.Parts {
		if g.PartID == p.ID {
			var ids []uuid.UUID
			for _, s := range g.Signups {
				ids = append(ids, s.UserID)
			}
			return ids
		}
	}
	return nil
}

func ids(v ...uuid.UUID) *[]uuid.UUID { return &v }

// --- List ---

func TestListGroupsByPart(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)
	_, err = e.svc.SignUp(ctx, e.manager, e.ev.ID)
	require.NoError(t, err)

	l, err := e.svc.List(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)

	require.Len(t, l.Parts, 3, "every part, empty ones too")
	assert.Equal(t, []uuid.UUID{e.singer.UserID}, group(l, vocal))
	assert.Equal(t, []uuid.UUID{e.singer.UserID, e.manager.UserID}, group(l, guitar), "earliest first")
	assert.Empty(t, group(l, perc))
	assert.NotNil(t, l.Parts[2].Signups, "[] in JSON, not null")
	assert.Equal(t, 2, l.PeopleCount, "people, not rows")
	assert.Equal(t, []uuid.UUID{vocal.ID, guitar.ID}, l.MyPartIDs)
	assert.Equal(t, []uuid.UUID{vocal.ID, guitar.ID}, l.ProfilePartIDs, "in display order")
	assert.True(t, l.SignupOpen)
}

func TestListBeforeSigningUp(t *testing.T) {
	e := newEnv()
	l, err := e.svc.List(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)
	assert.Empty(t, l.MyPartIDs)
	assert.Equal(t, []uuid.UUID{vocal.ID, guitar.ID}, l.ProfilePartIDs, "what signing up will use")
}

func TestListOfCancelledEvent(t *testing.T) {
	e := newEnv()
	e.cancel()

	_, err := e.svc.List(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, event.ErrNotFound)

	_, err = e.svc.List(ctx, e.manager, e.ev.ID)
	assert.NoError(t, err)
}

// --- SignUp / Withdraw (own) ---

func TestSignUpUsesProfileParts(t *testing.T) {
	e := newEnv()
	l, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{vocal.ID, guitar.ID}, l.MyPartIDs)
	first := e.store.signups[key{e.ev.ID, e.singer.UserID, vocal.ID}]

	_, err = e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err, "signing up twice is harmless")
	assert.Equal(t, first, e.store.signups[key{e.ev.ID, e.singer.UserID, vocal.ID}], "nothing rewritten")
}

func TestSignUpAgainKeepsTeamParts(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, ids(perc.ID))
	require.NoError(t, err, "the team may set any part for this event")

	l, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{perc.ID}, l.MyPartIDs, "the member pressing sign up does not undo the team's choice")
}

func TestSignUpRejects(t *testing.T) {
	e := newEnv()

	_, err := e.svc.SignUp(ctx, e.singer, uuid.New())
	assert.ErrorIs(t, err, event.ErrNotFound)

	noParts := e.store.members[e.singer.UserID]
	noParts.PartIDs = nil
	e.store.members[e.singer.UserID] = noParts
	_, err = e.svc.SignUp(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, ErrNoParts)

	inactive := e.store.members[e.singer.UserID]
	inactive.Active = false
	e.store.members[e.singer.UserID] = inactive
	_, err = e.svc.SignUp(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, ErrMemberInactive, "token older than the status change")

	_, err = e.svc.SignUp(ctx, auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}, e.ev.ID)
	assert.ErrorIs(t, err, auth.ErrForbidden, "account gone")
	assert.Empty(t, e.store.signups, "nothing saved")
}

func TestOwnSignUpOnlyWhileOpen(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SignUp(ctx, e.manager, e.ev.ID)
	require.NoError(t, err)

	e.close()
	_, err = e.svc.SignUp(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, ErrSignupClosed)
	_, err = e.svc.Withdraw(ctx, e.manager, e.ev.ID)
	assert.ErrorIs(t, err, ErrSignupClosed, "after closing, only the team's own routes remove a sign-up")
	assert.Len(t, e.store.signups, 1)
}

func TestWithdraw(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)

	l, err := e.svc.Withdraw(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)
	assert.Empty(t, l.MyPartIDs)
	assert.Equal(t, 0, l.PeopleCount)

	_, err = e.svc.Withdraw(ctx, e.singer, e.ev.ID)
	assert.NoError(t, err, "withdrawing twice is harmless")
}

func TestCancelledEventBlocksChanges(t *testing.T) {
	e := newEnv()
	e.cancel()

	_, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, event.ErrNotFound, "members cannot tell it exists")
	_, err = e.svc.Withdraw(ctx, e.singer, e.ev.ID)
	assert.ErrorIs(t, err, event.ErrNotFound)

	_, err = e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, nil)
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.RemoveFor(ctx, e.manager, e.ev.ID, e.singer.UserID)
	assert.ErrorIs(t, err, event.ErrCancelled)
}

// --- SetFor / RemoveFor (management team) ---

func TestTeamSignsUpWithProfileParts(t *testing.T) {
	e := newEnv()
	e.close()

	l, err := e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, nil)
	require.NoError(t, err, "any time")
	assert.Equal(t, []uuid.UUID{e.singer.UserID}, group(l, vocal))
	assert.Equal(t, []uuid.UUID{e.singer.UserID}, group(l, guitar))
}

func TestTeamChangesSignupsAfterClosing(t *testing.T) {
	e := newEnv()
	e.close()

	l, err := e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, ids(perc.ID, perc.ID))
	require.NoError(t, err, "any time, any part")
	assert.Equal(t, []uuid.UUID{e.singer.UserID}, group(l, perc))
	assert.Empty(t, group(l, vocal))

	l, err = e.svc.RemoveFor(ctx, e.manager, e.ev.ID, e.singer.UserID)
	require.NoError(t, err)
	assert.Equal(t, 0, l.PeopleCount)
}

func TestTeamRejects(t *testing.T) {
	e := newEnv()

	_, err := e.svc.SetFor(ctx, e.singer, e.ev.ID, e.manager.UserID, nil)
	assert.ErrorIs(t, err, auth.ErrForbidden)
	_, err = e.svc.RemoveFor(ctx, e.singer, e.ev.ID, e.manager.UserID)
	assert.ErrorIs(t, err, auth.ErrForbidden)

	_, err = e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, ids())
	var verr *ValidationError
	assert.ErrorAs(t, err, &verr, "an explicit empty list is a mistake, not \"profile parts\"")

	_, err = e.svc.SetFor(ctx, e.manager, e.ev.ID, uuid.New(), nil)
	assert.ErrorIs(t, err, ErrMemberNotFound)

	_, err = e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, ids(uuid.New()))
	assert.ErrorIs(t, err, ErrUnknownPart)
	assert.Empty(t, e.store.signups, "rolled back")

	inactive := e.store.members[e.singer.UserID]
	inactive.Active = false
	e.store.members[e.singer.UserID] = inactive
	_, err = e.svc.SetFor(ctx, e.manager, e.ev.ID, e.singer.UserID, nil)
	assert.ErrorIs(t, err, ErrMemberInactive)
}

func TestInactiveMemberStaysListed(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SignUp(ctx, e.singer, e.ev.ID)
	require.NoError(t, err)

	// The member leaves the club; the sign-up stays and the team can still remove it.
	inactive := e.store.members[e.singer.UserID]
	inactive.Active = false
	e.store.members[e.singer.UserID] = inactive

	l, err := e.svc.List(ctx, e.manager, e.ev.ID)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{e.singer.UserID}, group(l, vocal))

	_, err = e.svc.RemoveFor(ctx, e.manager, e.ev.ID, e.singer.UserID)
	assert.NoError(t, err)
}

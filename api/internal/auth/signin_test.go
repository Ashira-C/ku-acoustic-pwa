package auth

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSignInStore is an in-memory signInStore that copies the SQL guards.
type fakeSignInStore struct {
	byStudentID map[string]*memberRow
}

type memberRow struct {
	summary UserSummary
	active  bool
	sub     string
	email   string
}

func (f *fakeSignInStore) row(r *memberRow) signInUser {
	return signInUser{Summary: r.summary, Active: r.active, Linked: r.sub != ""}
}

func (f *fakeSignInStore) GetUserByGoogleSub(_ context.Context, sub string) (signInUser, error) {
	for _, r := range f.byStudentID {
		if r.sub == sub {
			return f.row(r), nil
		}
	}
	return signInUser{}, errUserNotFound
}

func (f *fakeSignInStore) GetUserByStudentID(_ context.Context, sid string) (signInUser, error) {
	r, ok := f.byStudentID[sid]
	if !ok {
		return signInUser{}, errUserNotFound
	}
	return f.row(r), nil
}

func (f *fakeSignInStore) GetUserSummary(_ context.Context, id uuid.UUID) (UserSummary, error) {
	for _, r := range f.byStudentID {
		if r.summary.ID == id {
			return r.summary, nil
		}
	}
	return UserSummary{}, errUserNotFound
}

func (f *fakeSignInStore) LinkGoogleAccount(_ context.Context, sid, sub, email string) error {
	for _, r := range f.byStudentID {
		if r.sub == sub || (r.email != "" && r.email == email) {
			return errLinkConflict // unique google_sub / email
		}
	}
	r, ok := f.byStudentID[sid]
	if !ok || !r.active || r.sub != "" {
		return errLinkNoRows
	}
	r.sub, r.email = sub, email
	return nil
}

type fakeStarter struct{ started []Principal }

func (f *fakeStarter) Start(_ context.Context, p Principal) (TokenPair, error) {
	f.started = append(f.started, p)
	return TokenPair{AccessToken: "access", RefreshToken: "refresh"}, nil
}

const (
	sidFree    = "6610000001" // imported, not linked yet
	sidLinked  = "6610000002" // already linked to subLinked
	sidAlumni  = "6610000003" // not ACTIVE
	subLinked  = "google-sub-linked"
	subNewUser = "google-sub-new"
)

type signInEnv struct {
	s       *SignIn
	store   *fakeSignInStore
	starter *fakeStarter
}

func newSignInEnv(t *testing.T) *signInEnv {
	t.Helper()
	mk := func(sid string, role Role, active bool, sub, email string) *memberRow {
		return &memberRow{
			summary: UserSummary{ID: uuid.New(), StudentID: sid, Name: "N " + sid, Nickname: "n", Role: role},
			active:  active, sub: sub, email: email,
		}
	}
	store := &fakeSignInStore{byStudentID: map[string]*memberRow{
		sidFree:   mk(sidFree, RoleMember, true, "", ""),
		sidLinked: mk(sidLinked, RoleManager, true, subLinked, "linked@ku.th"),
		sidAlumni: mk(sidAlumni, RoleMember, false, "", ""),
	}}
	starter := &fakeStarter{}
	s := NewSignIn(store, starter, testSecret, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &signInEnv{s: s, store: store, starter: starter}
}

func kuIdentity(sub, email string) GoogleIdentity {
	return GoogleIdentity{Subject: sub, Email: email, EmailVerified: true, HostedDomain: "ku.th", Name: "Someone"}
}

func TestCompleteRejectsNonKUAccounts(t *testing.T) {
	base := kuIdentity(subNewUser, "a@ku.th")
	tests := []struct {
		name string
		edit func(*GoogleIdentity)
	}{
		{"personal gmail", func(i *GoogleIdentity) { i.Email, i.HostedDomain = "a@gmail.com", "" }},
		{"ku.th email but no hd claim", func(i *GoogleIdentity) { i.HostedDomain = "" }},
		{"other workspace", func(i *GoogleIdentity) { i.Email, i.HostedDomain = "a@cu.ac.th", "cu.ac.th" }},
		{"lookalike domain", func(i *GoogleIdentity) { i.Email, i.HostedDomain = "a@ku.th.evil.com", "ku.th.evil.com" }},
		{"email not verified", func(i *GoogleIdentity) { i.EmailVerified = false }},
		{"no subject", func(i *GoogleIdentity) { i.Subject = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newSignInEnv(t)
			id := base
			tt.edit(&id)
			_, err := env.s.Complete(context.Background(), id)
			assert.ErrorIs(t, err, ErrNotKUAccount)
			assert.Empty(t, env.starter.started)
		})
	}
}

func TestCompleteLinkedMemberGetsSession(t *testing.T) {
	env := newSignInEnv(t)

	out, err := env.s.Complete(context.Background(), kuIdentity(subLinked, "Linked@KU.TH"))
	require.NoError(t, err)
	require.NotNil(t, out.Result)
	assert.Empty(t, out.LinkTicket)
	assert.Equal(t, sidLinked, out.Result.User.StudentID)
	require.Len(t, env.starter.started, 1)
	assert.Equal(t, RoleManager, env.starter.started[0].Role)
}

func TestCompleteInactiveLinkedMember(t *testing.T) {
	env := newSignInEnv(t)
	env.store.byStudentID[sidLinked].active = false

	_, err := env.s.Complete(context.Background(), kuIdentity(subLinked, "linked@ku.th"))
	assert.ErrorIs(t, err, ErrAccountInactive)
	assert.Empty(t, env.starter.started)
}

func TestFirstSignInThenLink(t *testing.T) {
	env := newSignInEnv(t)
	ctx := context.Background()

	out, err := env.s.Complete(ctx, kuIdentity(subNewUser, "New.Member@ku.th"))
	require.NoError(t, err)
	assert.Nil(t, out.Result, "not signed in until linked")
	require.NotEmpty(t, out.LinkTicket)

	res, err := env.s.Link(ctx, out.LinkTicket, "  "+sidFree+" ")
	require.NoError(t, err)
	assert.Equal(t, sidFree, res.User.StudentID)
	assert.Equal(t, subNewUser, env.store.byStudentID[sidFree].sub)
	assert.Equal(t, "new.member@ku.th", env.store.byStudentID[sidFree].email, "email stored lower-case")
	require.Len(t, env.starter.started, 1)

	// Next time the same Google account signs in directly.
	out, err = env.s.Complete(ctx, kuIdentity(subNewUser, "new.member@ku.th"))
	require.NoError(t, err)
	require.NotNil(t, out.Result)
	assert.Equal(t, sidFree, out.Result.User.StudentID)
}

func TestLinkRejects(t *testing.T) {
	tests := []struct {
		name    string
		sid     string
		sub     string // Google account in the ticket
		wantErr error
	}{
		{"not in member list", "6699999999", subNewUser, ErrStudentNotFound},
		{"empty student ID", "  ", subNewUser, ErrStudentNotFound},
		{"student ID too long", strings.Repeat("1", 21), subNewUser, ErrStudentNotFound},
		{"student already linked", sidLinked, subNewUser, ErrStudentAlreadyLinked},
		{"alumni", sidAlumni, subNewUser, ErrAccountInactive},
		{"Google account already linked to someone else", sidFree, subLinked, ErrGoogleAccountTaken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newSignInEnv(t)
			ticket, err := env.s.tickets.issue(kuIdentity(tt.sub, "x@ku.th"))
			require.NoError(t, err)

			_, err = env.s.Link(context.Background(), ticket, tt.sid)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, env.starter.started)
		})
	}
}

func TestReplayedLinkTicketCannotClaimSecondStudent(t *testing.T) {
	env := newSignInEnv(t)
	ctx := context.Background()
	env.store.byStudentID["6610000009"] = &memberRow{summary: UserSummary{ID: uuid.New(), StudentID: "6610000009"}, active: true}

	out, err := env.s.Complete(ctx, kuIdentity(subNewUser, "a@ku.th"))
	require.NoError(t, err)
	_, err = env.s.Link(ctx, out.LinkTicket, sidFree)
	require.NoError(t, err)

	// Same ticket again for another free student ID: blocked by unique google_sub.
	_, err = env.s.Link(ctx, out.LinkTicket, "6610000009")
	assert.ErrorIs(t, err, ErrGoogleAccountTaken)
}

func TestLinkTicketValidation(t *testing.T) {
	env := newSignInEnv(t)
	ctx := context.Background()

	// Expired.
	now := time.Now()
	env.s.tickets.now = func() time.Time { return now }
	ticket, err := env.s.tickets.issue(kuIdentity(subNewUser, "a@ku.th"))
	require.NoError(t, err)
	env.s.tickets.now = func() time.Time { return now.Add(linkTicketTTL + time.Second) }
	_, err = env.s.Link(ctx, ticket, sidFree)
	assert.ErrorIs(t, err, ErrLinkTicketInvalid)
	env.s.tickets.now = time.Now

	// Signed by another server (different secret).
	other := newLinkTickets("another-secret-that-is-32-bytes!!!")
	forged, err := other.issue(kuIdentity(subNewUser, "a@ku.th"))
	require.NoError(t, err)
	_, err = env.s.Link(ctx, forged, sidFree)
	assert.ErrorIs(t, err, ErrLinkTicketInvalid)

	// An access token is not a link ticket (different key and audience).
	access := newTestAccessTokens(t, time.Now())
	tok, _, err := access.Issue(Principal{UserID: uuid.New(), Role: RoleAdmin})
	require.NoError(t, err)
	_, err = env.s.Link(ctx, tok, sidFree)
	assert.ErrorIs(t, err, ErrLinkTicketInvalid)

	_, err = env.s.Link(ctx, "junk", sidFree)
	assert.ErrorIs(t, err, ErrLinkTicketInvalid)
}

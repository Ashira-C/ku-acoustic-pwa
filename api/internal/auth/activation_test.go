package auth

import (
	"context"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mailer "github.com/Ashira-C/ku-acoustic-pwa/api/internal/mail"
)

// fakeActivationUsers is an in-memory activationStore.
type fakeActivationUsers struct {
	byStudentID map[string]*loginUser
	emails      map[string]uuid.UUID // lower(email) -> owner
}

func (f *fakeActivationUsers) GetLoginUser(_ context.Context, studentID string) (loginUser, error) {
	u, ok := f.byStudentID[studentID]
	if !ok {
		return loginUser{}, errUserNotFound
	}
	return *u, nil
}

func (f *fakeActivationUsers) find(id uuid.UUID) *loginUser {
	for _, u := range f.byStudentID {
		if u.Summary.ID == id {
			return u
		}
	}
	return nil
}

func (f *fakeActivationUsers) GetUserSummary(_ context.Context, id uuid.UUID) (UserSummary, error) {
	return f.find(id).Summary, nil
}

func (f *fakeActivationUsers) EmailInUse(_ context.Context, email string) (bool, error) {
	_, ok := f.emails[strings.ToLower(email)]
	return ok, nil
}

// Activate copies the SQL guard: only ACTIVE accounts without a password.
func (f *fakeActivationUsers) Activate(_ context.Context, id uuid.UUID, email, hash string) error {
	u := f.find(id)
	if u == nil || u.PasswordHash != nil || !u.Active {
		return errActivateNoRows
	}
	if owner, ok := f.emails[email]; ok && owner != id {
		return errEmailConflict
	}
	u.PasswordHash = &hash
	f.emails[email] = id
	return nil
}

type captureMailer struct{ sent []mailer.Message }

func (c *captureMailer) Send(_ context.Context, m mailer.Message) error {
	c.sent = append(c.sent, m)
	return nil
}

var codeInBody = regexp.MustCompile(`\b[0-9]{6}\b`)

func (c *captureMailer) lastCode(t *testing.T) string {
	t.Helper()
	require.NotEmpty(t, c.sent, "an email should have been sent")
	code := codeInBody.FindString(c.sent[len(c.sent)-1].Body)
	require.NotEmpty(t, code)
	return code
}

type activationEnv struct {
	act     *Activation
	users   *fakeActivationUsers
	mail    *captureMailer
	starter *fakeStarter
}

const (
	sidNew       = "6610000010" // imported, not activated
	sidActivated = "6610000011" // already has a password
	sidAlumni    = "6610000012" // not ACTIVE
)

func newActivationEnv(t *testing.T) *activationEnv {
	t.Helper()
	existing := "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g"
	mk := func(sid string, active bool, pw *string) *loginUser {
		return &loginUser{
			Summary:      UserSummary{ID: uuid.New(), StudentID: sid, Name: "N " + sid, Nickname: "n", Role: RoleMember},
			Active:       active,
			PasswordHash: pw,
		}
	}
	users := &fakeActivationUsers{
		byStudentID: map[string]*loginUser{
			sidNew:       mk(sidNew, true, nil),
			sidActivated: mk(sidActivated, true, &existing),
			sidAlumni:    mk(sidAlumni, false, nil),
		},
		emails: map[string]uuid.UUID{},
	}
	store, _ := newTestOTPStore(t)
	mail := &captureMailer{}
	starter := &fakeStarter{}

	act := NewActivation(users, store, newTestHasher(), starter, mail, slog.New(slog.NewTextHandler(io.Discard, nil)))
	act.runAsync = func(f func()) { f() } // send inline so the test can read the email
	return &activationEnv{act: act, users: users, mail: mail, starter: starter}
}

func TestActivationHappyPath(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()

	require.NoError(t, env.act.Request(ctx, " "+sidNew+" ", "  Peak.A@KU.TH "))
	require.Len(t, env.mail.sent, 1)
	assert.Equal(t, "peak.a@ku.th", env.mail.sent[0].To, "email is normalized")

	ticket, err := env.act.Verify(ctx, sidNew, env.mail.lastCode(t))
	require.NoError(t, err)

	res, err := env.act.Complete(ctx, ticket, "a good long password")
	require.NoError(t, err)

	assert.Equal(t, sidNew, res.User.StudentID)
	assert.NotNil(t, env.users.byStudentID[sidNew].PasswordHash, "password saved")
	assert.Contains(t, env.users.emails, "peak.a@ku.th", "verified email saved")
	require.Len(t, env.starter.started, 1, "signed in right away")
}

func TestActivationRequestLooksTheSameForEveryone(t *testing.T) {
	tests := []struct {
		name      string
		studentID string
		wantMail  bool
	}{
		{"activatable account", sidNew, true},
		{"unknown student ID", "6699999999", false},
		{"already activated", sidActivated, false},
		{"alumni", sidAlumni, false},
		{"empty student ID", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newActivationEnv(t)
			err := env.act.Request(context.Background(), tt.studentID, "x@ku.th")
			assert.NoError(t, err, "same answer either way")
			assert.Equal(t, tt.wantMail, len(env.mail.sent) == 1)
		})
	}
}

func TestActivationRequestRejectsNonKUEmail(t *testing.T) {
	for _, email := range []string{"", "a@gmail.com", "a@ku.th.evil.com", "a@x.ku.th", "Peak <a@ku.th>", "a@@ku.th", "@ku.th"} {
		t.Run(email, func(t *testing.T) {
			env := newActivationEnv(t)
			err := env.act.Request(context.Background(), sidNew, email)
			assert.ErrorIs(t, err, ErrInvalidEmail)
			assert.Empty(t, env.mail.sent)
		})
	}
}

func TestActivationRequestSkipsEmailUsedByAnotherAccount(t *testing.T) {
	env := newActivationEnv(t)
	env.users.emails["taken@ku.th"] = uuid.New()

	assert.NoError(t, env.act.Request(context.Background(), sidNew, "taken@ku.th"))
	assert.Empty(t, env.mail.sent)
}

func TestActivationRequestRateLimitIsSilent(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th"))
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th")) // inside the 60 s cooldown
	assert.Len(t, env.mail.sent, 1, "second request sends nothing but still returns OK")
}

func TestActivationVerifyRejects(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th"))
	code := env.mail.lastCode(t)

	for _, tc := range []struct{ name, sid, code string }{
		{"not 6 digits", sidNew, "12345"},
		{"letters", sidNew, "12345a"},
		{"unknown student", "6699999999", code},
		{"another student", sidActivated, code},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.act.Verify(ctx, tc.sid, tc.code)
			assert.ErrorIs(t, err, ErrOTPInvalid)
		})
	}
}

func TestActivationWeakPasswordKeepsTicket(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th"))
	ticket, err := env.act.Verify(ctx, sidNew, env.mail.lastCode(t))
	require.NoError(t, err)

	_, err = env.act.Complete(ctx, ticket, "short")
	assert.True(t, IsWeakPassword(err))
	_, err = env.act.Complete(ctx, ticket, "pw"+sidNew+"pw")
	assert.True(t, IsWeakPassword(err), "student ID inside the password")

	// The same ticket still works with a good password.
	_, err = env.act.Complete(ctx, ticket, "a good long password")
	assert.NoError(t, err)

	// But only once.
	_, err = env.act.Complete(ctx, ticket, "a good long password")
	assert.ErrorIs(t, err, ErrTicketInvalid)
}

func TestActivationCompleteWhenAccountChangedMeanwhile(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th"))
	ticket, err := env.act.Verify(ctx, sidNew, env.mail.lastCode(t))
	require.NoError(t, err)

	// Someone else claimed the same email in between (it was free at request time).
	env.users.emails["a@ku.th"] = uuid.New()
	_, err = env.act.Complete(ctx, ticket, "a good long password")
	assert.ErrorIs(t, err, ErrEmailTaken)
	assert.Empty(t, env.starter.started)
}

func TestActivationCompleteRejectsAlreadyActivated(t *testing.T) {
	env := newActivationEnv(t)
	ctx := context.Background()
	require.NoError(t, env.act.Request(ctx, sidNew, "a@ku.th"))
	ticket, err := env.act.Verify(ctx, sidNew, env.mail.lastCode(t))
	require.NoError(t, err)

	// Activated through another browser meanwhile.
	h := "x"
	env.users.byStudentID[sidNew].PasswordHash = &h

	_, err = env.act.Complete(ctx, ticket, "a good long password")
	assert.ErrorIs(t, err, ErrAlreadyActivated)
}

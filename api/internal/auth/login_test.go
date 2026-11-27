package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCreds is an in-memory credentialStore keyed by student ID.
type fakeCreds struct {
	byStudentID map[string]*loginUser
	updated     map[uuid.UUID]string
	updateErr   error
}

func (f *fakeCreds) GetLoginUser(_ context.Context, studentID string) (loginUser, error) {
	u, ok := f.byStudentID[studentID]
	if !ok {
		return loginUser{}, errUserNotFound
	}
	return *u, nil
}

func (f *fakeCreds) GetUserSummary(_ context.Context, id uuid.UUID) (UserSummary, error) {
	for _, u := range f.byStudentID {
		if u.Summary.ID == id {
			return u.Summary, nil
		}
	}
	return UserSummary{}, errors.New("not found")
}

func (f *fakeCreds) UpdatePasswordHash(_ context.Context, id uuid.UUID, hash string) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updated[id] = hash
	return nil
}

// countingHasher wraps the real hasher and records which hashes were verified.
type countingHasher struct {
	*PasswordHasher
	verified []string
}

func (c *countingHasher) Verify(ctx context.Context, password, encoded string) (bool, error) {
	c.verified = append(c.verified, encoded)
	return c.PasswordHasher.Verify(ctx, password, encoded)
}

type fakeStarter struct{ started []Principal }

func (f *fakeStarter) Start(_ context.Context, p Principal) (TokenPair, error) {
	f.started = append(f.started, p)
	return TokenPair{AccessToken: "access", RefreshToken: "refresh"}, nil
}

type loginEnv struct {
	auth    *Authenticator
	creds   *fakeCreds
	hasher  *countingHasher
	starter *fakeStarter
}

const goodPassword = "correct horse battery staple"

func newLoginEnv(t *testing.T) *loginEnv {
	t.Helper()
	ctx := context.Background()
	hasher := &countingHasher{PasswordHasher: newTestHasher()}
	hash, err := hasher.Hash(ctx, goodPassword)
	require.NoError(t, err)

	user := func(studentID string, role Role, activated, active bool) *loginUser {
		u := &loginUser{
			Summary: UserSummary{ID: uuid.New(), StudentID: studentID, Name: "Test " + studentID, Nickname: "T", Role: role},
			Active:  active,
		}
		if activated {
			h := hash
			u.PasswordHash = &h
		}
		return u
	}
	creds := &fakeCreds{
		byStudentID: map[string]*loginUser{
			"6610000001": user("6610000001", RoleMember, true, true),  // normal member
			"6610000002": user("6610000002", RoleMember, false, true), // imported, not activated
			"6610000003": user("6610000003", RoleMember, true, false), // ALUMNI / INACTIVE
			"6610000004": user("6610000004", RoleManager, true, true), // manager
		},
		updated: map[uuid.UUID]string{},
	}
	starter := &fakeStarter{}

	a, err := NewAuthenticator(ctx, creds, hasher, starter, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	hasher.verified = nil // ignore anything done during setup
	return &loginEnv{auth: a, creds: creds, hasher: hasher, starter: starter}
}

func TestLoginSuccess(t *testing.T) {
	env := newLoginEnv(t)

	res, err := env.auth.Login(context.Background(), "  6610000004 ", goodPassword) // spaces are trimmed
	require.NoError(t, err)

	assert.Equal(t, "6610000004", res.User.StudentID)
	assert.Equal(t, RoleManager, res.User.Role)
	assert.Equal(t, "access", res.Tokens.AccessToken)
	require.Len(t, env.starter.started, 1)
	assert.Equal(t, Principal{UserID: res.User.ID, Role: RoleManager}, env.starter.started[0])
}

func TestLoginFailuresLookTheSame(t *testing.T) {
	tests := []struct {
		name          string
		studentID     string
		password      string
		wantErr       error
		wantDummyHash bool // the dummy hash must be verified so timing matches a real account
	}{
		{"wrong password", "6610000001", "wrong", ErrInvalidCredentials, false},
		{"unknown student ID", "6699999999", goodPassword, ErrInvalidCredentials, true},
		{"not activated yet", "6610000002", goodPassword, ErrInvalidCredentials, true},
		{"inactive, wrong password", "6610000003", "wrong", ErrInvalidCredentials, false},
		{"inactive, right password", "6610000003", goodPassword, ErrAccountInactive, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newLoginEnv(t)

			_, err := env.auth.Login(context.Background(), tt.studentID, tt.password)
			assert.ErrorIs(t, err, tt.wantErr)

			require.Len(t, env.hasher.verified, 1, "exactly one argon2 verification per attempt")
			assert.Equal(t, tt.wantDummyHash, env.hasher.verified[0] == env.auth.dummyHash)
			assert.Empty(t, env.starter.started, "no session on failure")
		})
	}
}

func TestLoginRejectsOutOfBoundsInputWithoutHashing(t *testing.T) {
	long := make([]byte, maxPasswordLen+1)
	for i := range long {
		long[i] = 'a'
	}
	tests := []struct {
		name, studentID, password string
	}{
		{"empty student ID", "", goodPassword},
		{"only spaces", "   ", goodPassword},
		{"student ID too long", "123456789012345678901", goodPassword},
		{"empty password", "6610000001", ""},
		{"password too long", "6610000001", string(long)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newLoginEnv(t)
			_, err := env.auth.Login(context.Background(), tt.studentID, tt.password)
			assert.ErrorIs(t, err, ErrInvalidCredentials)
			assert.Empty(t, env.hasher.verified)
		})
	}
}

func TestLoginUpgradesOldHash(t *testing.T) {
	env := newLoginEnv(t)
	u := env.creds.byStudentID["6610000001"]

	// Simulate a hash made with weaker, older parameters.
	weak := NewPasswordHasher(Argon2Params{Memory: 32, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 1)
	old, err := weak.Hash(context.Background(), goodPassword)
	require.NoError(t, err)
	u.PasswordHash = &old

	_, err = env.auth.Login(context.Background(), "6610000001", goodPassword)
	require.NoError(t, err)

	newHash, ok := env.creds.updated[u.Summary.ID]
	require.True(t, ok, "hash should be upgraded")
	assert.False(t, env.hasher.NeedsRehash(newHash))
}

func TestLoginSucceedsEvenIfRehashFails(t *testing.T) {
	env := newLoginEnv(t)
	env.creds.updateErr = errors.New("db down")
	u := env.creds.byStudentID["6610000001"]
	weak := NewPasswordHasher(Argon2Params{Memory: 32, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 1)
	old, err := weak.Hash(context.Background(), goodPassword)
	require.NoError(t, err)
	u.PasswordHash = &old

	_, err = env.auth.Login(context.Background(), "6610000001", goodPassword)
	assert.NoError(t, err)
}

func TestLoginReturnsBusyWhenHashingSlotsStayFull(t *testing.T) {
	env := newLoginEnv(t)
	// Occupy every slot of the real hasher.
	for i := 0; i < cap(env.hasher.slots); i++ {
		env.hasher.slots <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(env.hasher.slots); i++ {
			<-env.hasher.slots
		}
	}()

	env.auth.hashWait = 50 * time.Millisecond // keep the test fast

	_, err := env.auth.Login(context.Background(), "6610000001", goodPassword)
	assert.ErrorIs(t, err, ErrBusy)
}

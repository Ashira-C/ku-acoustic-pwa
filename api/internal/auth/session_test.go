package auth

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStore keeps refresh tokens in memory and copies the repository's rules,
// so the session logic can be tested without Postgres.
type fakeStore struct {
	rows map[string]*refreshRecord // key: string(hash)
}

func newFakeStore() *fakeStore { return &fakeStore{rows: map[string]*refreshRecord{}} }

func (f *fakeStore) Create(_ context.Context, userID, familyID uuid.UUID, hash []byte, exp time.Time) error {
	f.rows[string(hash)] = &refreshRecord{UserID: userID, FamilyID: familyID, ExpiresAt: exp}
	return nil
}

func (f *fakeStore) GetByHash(_ context.Context, hash []byte) (refreshRecord, error) {
	r, ok := f.rows[string(hash)]
	if !ok {
		return refreshRecord{}, errTokenNotFound
	}
	return *r, nil
}

func (f *fakeStore) Rotate(_ context.Context, oldHash, newHash []byte, now time.Time) error {
	old, ok := f.rows[string(oldHash)]
	if !ok || old.RotatedAt != nil || old.RevokedAt != nil || !old.ExpiresAt.After(now) {
		return errTokenNotActive
	}
	t := now
	old.RotatedAt = &t
	f.rows[string(newHash)] = &refreshRecord{UserID: old.UserID, FamilyID: old.FamilyID, ExpiresAt: old.ExpiresAt}
	return nil
}

func (f *fakeStore) revokeWhere(match func(*refreshRecord) bool, now time.Time) {
	for _, r := range f.rows {
		if r.RevokedAt == nil && match(r) {
			t := now
			r.RevokedAt = &t
		}
	}
}

func (f *fakeStore) RevokeFamily(_ context.Context, familyID uuid.UUID, now time.Time) error {
	f.revokeWhere(func(r *refreshRecord) bool { return r.FamilyID == familyID }, now)
	return nil
}

func (f *fakeStore) RevokeAllForUser(_ context.Context, userID uuid.UUID, now time.Time) error {
	f.revokeWhere(func(r *refreshRecord) bool { return r.UserID == userID }, now)
	return nil
}

func (f *fakeStore) DeleteExpiredForUser(_ context.Context, userID uuid.UUID, now time.Time) error {
	for k, r := range f.rows {
		if r.UserID == userID && !r.ExpiresAt.After(now) {
			delete(f.rows, k)
		}
	}
	return nil
}

type fakeUsers map[uuid.UUID]sessionUser

func (f fakeUsers) GetSessionUser(_ context.Context, id uuid.UUID) (sessionUser, error) {
	return f[id], nil
}

// testEnv wires Sessions to fakes and a clock the test can move forward.
type testEnv struct {
	sessions *Sessions
	store    *fakeStore
	users    fakeUsers
	clock    time.Time
	user     Principal
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	env := &testEnv{store: newFakeStore(), users: fakeUsers{}, clock: testNow}
	env.user = Principal{UserID: uuid.New(), Role: RoleMember}
	env.users[env.user.UserID] = sessionUser{ID: env.user.UserID, Role: env.user.Role, CanSignIn: true}

	access, err := NewAccessTokens(testSecret, 15*time.Minute)
	require.NoError(t, err)
	access.now = func() time.Time { return env.clock }

	env.sessions = NewSessions(env.store, env.users, access, SessionConfig{
		RefreshTTL: 14 * 24 * time.Hour,
		ReuseGrace: 10 * time.Second,
	})
	env.sessions.now = func() time.Time { return env.clock }
	return env
}

func (e *testEnv) advance(d time.Duration) { e.clock = e.clock.Add(d) }

func TestStartIssuesUsablePair(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	pair, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	assert.Equal(t, testNow.Add(14*24*time.Hour), pair.RefreshExpiresAt)
	assert.Equal(t, testNow.Add(15*time.Minute), pair.AccessExpiresAt)
	assert.True(t, wellFormedRefreshToken(pair.RefreshToken))

	// Only the hash is stored, never the raw token.
	_, rawStored := env.store.rows[pair.RefreshToken]
	assert.False(t, rawStored)
	assert.Len(t, env.store.rows, 1)
}

func TestRefreshRotatesToken(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	first, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	env.advance(20 * time.Minute)
	second, err := env.sessions.Refresh(ctx, first.RefreshToken)
	require.NoError(t, err)

	assert.NotEqual(t, first.RefreshToken, second.RefreshToken)
	// Rotation keeps the family's original expiry: no endless sliding session.
	assert.Equal(t, first.RefreshExpiresAt, second.RefreshExpiresAt)

	// The new token keeps working.
	env.advance(20 * time.Minute)
	_, err = env.sessions.Refresh(ctx, second.RefreshToken)
	assert.NoError(t, err)
}

func TestRefreshUsesCurrentRole(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	pair, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	// Promoted to MANAGER after logging in.
	env.users[env.user.UserID] = sessionUser{ID: env.user.UserID, Role: RoleManager, CanSignIn: true}

	next, err := env.sessions.Refresh(ctx, pair.RefreshToken)
	require.NoError(t, err)
	p, err := env.sessions.access.Verify(next.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, RoleManager, p.Role)
}

func TestRefreshWithinGraceIsTreatedAsTabRace(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	first, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	second, err := env.sessions.Refresh(ctx, first.RefreshToken) // tab A wins
	require.NoError(t, err)

	env.advance(3 * time.Second)
	_, err = env.sessions.Refresh(ctx, first.RefreshToken) // tab B, a moment late
	assert.ErrorIs(t, err, ErrRefreshTokenRotated)

	// The family survives: tab B retries with the cookie that now holds the new token.
	_, err = env.sessions.Refresh(ctx, second.RefreshToken)
	assert.NoError(t, err)
}

func TestRefreshReuseAfterGraceRevokesFamily(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	stolen, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	current, err := env.sessions.Refresh(ctx, stolen.RefreshToken) // real user refreshes
	require.NoError(t, err)

	env.advance(time.Minute)
	_, err = env.sessions.Refresh(ctx, stolen.RefreshToken) // attacker replays the old token
	assert.ErrorIs(t, err, ErrRefreshTokenReused)

	// The whole family is dead, including the real user's current token.
	_, err = env.sessions.Refresh(ctx, current.RefreshToken)
	assert.ErrorIs(t, err, ErrInvalidRefreshToken)
}

func TestRefreshRejectsInvalidTokens(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	pair, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)
	unknown, _, err := newRefreshToken()
	require.NoError(t, err)

	tests := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"wrong length", "abc"},
		{"not base64url", pair.RefreshToken[:len(pair.RefreshToken)-1] + "!"},
		{"well formed but unknown", unknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := env.sessions.Refresh(ctx, tt.token)
			assert.ErrorIs(t, err, ErrInvalidRefreshToken)
		})
	}
}

func TestRefreshRejectsExpiredFamily(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	pair, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	env.advance(14*24*time.Hour + time.Second)
	_, err = env.sessions.Refresh(ctx, pair.RefreshToken)
	assert.ErrorIs(t, err, ErrInvalidRefreshToken)
}

func TestRefreshEndsSessionsOfUserWhoCanNoLongerSignIn(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	phone, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)
	laptop, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	// Admin sets the member to ALUMNI.
	env.users[env.user.UserID] = sessionUser{ID: env.user.UserID, Role: RoleMember, CanSignIn: false}

	_, err = env.sessions.Refresh(ctx, phone.RefreshToken)
	assert.ErrorIs(t, err, ErrInvalidRefreshToken)

	// Every device is logged out, not only the one that tried.
	for _, r := range env.store.rows {
		assert.NotNil(t, r.RevokedAt)
	}
	_ = laptop
}

func TestLogoutRevokesOnlyThatSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	phone, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)
	laptop, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	require.NoError(t, env.sessions.Logout(ctx, phone.RefreshToken))

	_, err = env.sessions.Refresh(ctx, phone.RefreshToken)
	assert.ErrorIs(t, err, ErrInvalidRefreshToken, "logged out, even right away")
	_, err = env.sessions.Refresh(ctx, laptop.RefreshToken)
	assert.NoError(t, err)

	// Logging out with junk or an unknown token is not an error.
	assert.NoError(t, env.sessions.Logout(ctx, "junk"))
}

// Covers the frontend rule agreed on 2026-11-24: if a retry still gets
// "already rotated", someone else is refreshing this family (the cookie did not
// change), so the frontend calls logout with the old token before going to login.
// Logout must then kill the whole family, including the other party's new token.
func TestLogoutWithRotatedTokenEndsFamily(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	victim, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	// An attacker holding a copy refreshes first and gets the new token.
	attacker, err := env.sessions.Refresh(ctx, victim.RefreshToken)
	require.NoError(t, err)

	// The real user's tab tries, and tries again: still "rotated".
	_, err = env.sessions.Refresh(ctx, victim.RefreshToken)
	assert.ErrorIs(t, err, ErrRefreshTokenRotated)
	_, err = env.sessions.Refresh(ctx, victim.RefreshToken)
	assert.ErrorIs(t, err, ErrRefreshTokenRotated)

	require.NoError(t, env.sessions.Logout(ctx, victim.RefreshToken))

	_, err = env.sessions.Refresh(ctx, attacker.RefreshToken)
	assert.ErrorIs(t, err, ErrInvalidRefreshToken)
}

func TestRevokeAllEndsEverySession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	phone, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)
	laptop, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	require.NoError(t, env.sessions.RevokeAll(ctx, env.user.UserID))

	for _, tok := range []string{phone.RefreshToken, laptop.RefreshToken} {
		_, err := env.sessions.Refresh(ctx, tok)
		assert.ErrorIs(t, err, ErrInvalidRefreshToken)
	}
}

func TestStartDeletesExpiredRowsOfThatUser(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	_, err := env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	env.advance(15 * 24 * time.Hour) // first family has expired
	_, err = env.sessions.Start(ctx, env.user)
	require.NoError(t, err)

	assert.Len(t, env.store.rows, 1, "only the new session should remain")
}

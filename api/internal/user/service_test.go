package user

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

type fakeStore struct {
	members  map[uuid.UUID]*Member
	unlinked []uuid.UUID
}

func (f *fakeStore) GetMember(_ context.Context, id uuid.UUID) (Member, error) {
	m, ok := f.members[id]
	if !ok {
		return Member{}, ErrNotFound
	}
	return *m, nil
}

func (f *fakeStore) UnlinkGoogle(_ context.Context, id uuid.UUID) error {
	m, ok := f.members[id]
	if !ok {
		return ErrNotFound
	}
	m.Linked = false
	f.unlinked = append(f.unlinked, id)
	return nil
}

type fakeRevoker struct {
	revoked []uuid.UUID
	err     error
}

func (f *fakeRevoker) RevokeAll(_ context.Context, id uuid.UUID) error {
	f.revoked = append(f.revoked, id)
	return f.err
}

type env struct {
	svc     *Service
	store   *fakeStore
	revoker *fakeRevoker
	admin   *Member
	manager *Member
	target  *Member
}

func newEnv() *env {
	mk := func(sid string, role auth.Role) *Member {
		return &Member{ID: uuid.New(), StudentID: sid, Role: role, Active: true, Linked: true}
	}
	e := &env{
		admin:   mk("6610000001", auth.RoleAdmin),
		manager: mk("6610000002", auth.RoleManager),
		target:  mk("6610000003", auth.RoleMember),
		revoker: &fakeRevoker{},
	}
	e.store = &fakeStore{members: map[uuid.UUID]*Member{
		e.admin.ID: e.admin, e.manager.ID: e.manager, e.target.ID: e.target,
	}}
	e.svc = NewService(e.store, e.revoker, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return e
}

func principal(m *Member) auth.Principal { return auth.Principal{UserID: m.ID, Role: m.Role} }

func TestUnlinkGoogleByAdmin(t *testing.T) {
	e := newEnv()

	require.NoError(t, e.svc.UnlinkGoogle(context.Background(), principal(e.admin), e.target.ID))

	assert.False(t, e.target.Linked)
	assert.Equal(t, []uuid.UUID{e.target.ID}, e.revoker.revoked, "all sessions of the member end")
}

func TestUnlinkGoogleRechecksRoleInDatabase(t *testing.T) {
	e := newEnv()
	// Token still says ADMIN, but the account was demoted a minute ago.
	stale := principal(e.admin)
	e.admin.Role = auth.RoleManager

	err := e.svc.UnlinkGoogle(context.Background(), stale, e.target.ID)
	assert.ErrorIs(t, err, auth.ErrForbidden)
	assert.Empty(t, e.store.unlinked)
}

func TestUnlinkGoogleRejects(t *testing.T) {
	tests := []struct {
		name    string
		actor   func(*env) auth.Principal
		target  func(*env) uuid.UUID
		setup   func(*env)
		wantErr error
	}{
		{"manager", func(e *env) auth.Principal { return principal(e.manager) }, func(e *env) uuid.UUID { return e.target.ID }, nil, auth.ErrForbidden},
		{"deactivated admin", func(e *env) auth.Principal { return principal(e.admin) }, func(e *env) uuid.UUID { return e.target.ID },
			func(e *env) { e.admin.Active = false }, auth.ErrForbidden},
		{"actor no longer exists", func(*env) auth.Principal { return auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin} },
			func(e *env) uuid.UUID { return e.target.ID }, nil, auth.ErrForbidden},
		{"self", func(e *env) auth.Principal { return principal(e.admin) }, func(e *env) uuid.UUID { return e.admin.ID }, nil, ErrCannotUnlinkSelf},
		{"unknown target", func(e *env) auth.Principal { return principal(e.admin) }, func(*env) uuid.UUID { return uuid.New() }, nil, ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			if tt.setup != nil {
				tt.setup(e)
			}
			err := e.svc.UnlinkGoogle(context.Background(), tt.actor(e), tt.target(e))
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, e.store.unlinked)
			assert.Empty(t, e.revoker.revoked)
		})
	}
}

func TestUnlinkGoogleReportsRevokeFailure(t *testing.T) {
	e := newEnv()
	e.revoker.err = errors.New("db down")

	err := e.svc.UnlinkGoogle(context.Background(), principal(e.admin), e.target.ID)
	assert.Error(t, err)
	assert.False(t, e.target.Linked, "unlink already happened; old sessions still die at their next refresh")
}

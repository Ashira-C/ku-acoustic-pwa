package user

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// Parts the fake "database" knows about.
var (
	partGuitar = uuid.New()
	partVocal  = uuid.New()
	partNames  = map[uuid.UUID]string{partGuitar: "Guitar", partVocal: "Vocal"}
)

// fakeStore is an in-memory store. InTx restores a snapshot when fn fails,
// like a real rollback, so tests can check that nothing was half-written.
type fakeStore struct {
	members  map[uuid.UUID]*Member
	unlinked []uuid.UUID
	txCount  int
}

func (f *fakeStore) GetMember(_ context.Context, id uuid.UUID) (Member, error) {
	m, ok := f.members[id]
	if !ok {
		return Member{}, ErrNotFound
	}
	return *m, nil
}

func (f *fakeStore) ListMembers(_ context.Context, status *Status) ([]Member, error) {
	var out []Member
	for _, m := range f.members {
		if status == nil || m.Status == *status {
			out = append(out, *m)
		}
	}
	return out, nil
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

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	f.txCount++
	snapshot := make(map[uuid.UUID]Member, len(f.members))
	for id, m := range f.members {
		snapshot[id] = *m
	}
	if err := fn(f); err != nil {
		f.members = make(map[uuid.UUID]*Member, len(snapshot))
		for id, m := range snapshot {
			f.members[id] = &m
		}
		return err
	}
	return nil
}

func (f *fakeStore) ActiveAdminIDs(context.Context) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, m := range f.members {
		if m.Role == auth.RoleAdmin && m.Active() {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

func (f *fakeStore) LockMember(ctx context.Context, id uuid.UUID) (Member, error) {
	return f.GetMember(ctx, id)
}

func (f *fakeStore) CreateMember(_ context.Context, in NewMember) (uuid.UUID, error) {
	for _, m := range f.members {
		if m.StudentID == in.StudentID {
			return uuid.Nil, ErrStudentIDTaken
		}
	}
	m := &Member{
		ID: uuid.New(), StudentID: in.StudentID, Name: in.Name, Nickname: in.Nickname,
		Role: auth.RoleMember, Status: StatusActive, Parts: []PartRef{},
	}
	f.members[m.ID] = m
	return m.ID, nil
}

func (f *fakeStore) UpdateProfile(_ context.Context, id uuid.UUID, studentID, name, nickname string) error {
	for _, m := range f.members {
		if m.ID != id && m.StudentID == studentID {
			return ErrStudentIDTaken
		}
	}
	m := f.members[id]
	m.StudentID, m.Name, m.Nickname = studentID, name, nickname
	return nil
}

func (f *fakeStore) ReplaceParts(_ context.Context, id uuid.UUID, partIDs []uuid.UUID) error {
	parts := []PartRef{}
	for _, pid := range partIDs {
		name, ok := partNames[pid]
		if !ok {
			return ErrUnknownPart
		}
		parts = append(parts, PartRef{ID: pid, Name: name})
	}
	f.members[id].Parts = parts
	return nil
}

func (f *fakeStore) SetRole(_ context.Context, id uuid.UUID, role auth.Role) error {
	f.members[id].Role = role
	return nil
}

func (f *fakeStore) SetStatus(_ context.Context, id uuid.UUID, status Status) error {
	f.members[id].Status = status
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
		return &Member{
			ID: uuid.New(), StudentID: sid, Name: "Name " + sid, Nickname: "Nick",
			Role: role, Status: StatusActive, Linked: true,
			Parts: []PartRef{{ID: partGuitar, Name: "Guitar"}},
		}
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

// get reads a member's current state from the fake database
// (InTx may have replaced the pointers after a rollback).
func (e *env) get(id uuid.UUID) Member { return *e.store.members[id] }

func principal(m *Member) auth.Principal { return auth.Principal{UserID: m.ID, Role: m.Role} }

func ptr[T any](v T) *T { return &v }

var ctx = context.Background()

// --- List / Get ---

func TestListFiltersByStatus(t *testing.T) {
	e := newEnv()
	e.target.Status = StatusAlumni

	all, err := e.svc.List(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, all, 3)

	alumni, err := e.svc.List(ctx, ptr(StatusAlumni))
	require.NoError(t, err)
	require.Len(t, alumni, 1)
	assert.Equal(t, e.target.ID, alumni[0].ID)

	_, err = e.svc.List(ctx, ptr(Status("GONE")))
	var verr *ValidationError
	assert.ErrorAs(t, err, &verr)
}

// --- Create ---

func TestCreateMember(t *testing.T) {
	e := newEnv()

	m, err := e.svc.Create(ctx, principal(e.manager), NewMember{
		StudentID: " 6710000009 ",
		Name:      "  สมชาย   ใจดี ",
		Nickname:  "เเบงค์",
		PartIDs:   []uuid.UUID{partVocal, partGuitar, partVocal},
	})
	require.NoError(t, err)

	assert.Equal(t, "6710000009", m.StudentID)
	assert.Equal(t, "สมชาย ใจดี", m.Name, "spaces are cleaned like the importer does")
	assert.Equal(t, "แบงค์", m.Nickname, "เเ typo is fixed")
	assert.Equal(t, auth.RoleMember, m.Role)
	assert.Equal(t, StatusActive, m.Status)
	assert.False(t, m.Linked)
	assert.Equal(t, []PartRef{{partVocal, "Vocal"}, {partGuitar, "Guitar"}}, m.Parts, "duplicates dropped, order kept")
}

func TestCreateMemberRejects(t *testing.T) {
	valid := func() NewMember {
		return NewMember{StudentID: "6710000009", Name: "A B", Nickname: "A", PartIDs: []uuid.UUID{partGuitar}}
	}
	tests := []struct {
		name    string
		actor   func(*env) auth.Principal
		edit    func(*NewMember)
		wantErr error
		field   string // for validation errors
	}{
		{"bad student ID", nil, func(m *NewMember) { m.StudentID = "66100" }, nil, "student_id"},
		{"empty name", nil, func(m *NewMember) { m.Name = "   " }, nil, "name"},
		{"empty nickname", nil, func(m *NewMember) { m.Nickname = "" }, nil, "nickname"},
		{"long nickname", nil, func(m *NewMember) { m.Nickname = strings.Repeat("ก", 51) }, nil, "nickname"},
		{"no part", nil, func(m *NewMember) { m.PartIDs = nil }, nil, "part_ids"},
		{"unknown part", nil, func(m *NewMember) { m.PartIDs = []uuid.UUID{uuid.New()} }, ErrUnknownPart, ""},
		{"student ID taken", nil, func(m *NewMember) { m.StudentID = "6610000003" }, ErrStudentIDTaken, ""},
		{"member", func(e *env) auth.Principal { return principal(e.target) }, nil, auth.ErrForbidden, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			in := valid()
			if tt.edit != nil {
				tt.edit(&in)
			}
			actor := principal(e.manager)
			if tt.actor != nil {
				actor = tt.actor(e)
			}

			_, err := e.svc.Create(ctx, actor, in)

			if tt.field != "" {
				var verr *ValidationError
				require.ErrorAs(t, err, &verr)
				assert.Equal(t, tt.field, verr.Field)
			} else {
				assert.ErrorIs(t, err, tt.wantErr)
			}
			assert.Len(t, e.store.members, 3, "nothing was added (unknown part rolls the new row back)")
		})
	}
}

// --- UpdateProfile ---

func TestUpdateProfilePartial(t *testing.T) {
	e := newEnv()
	e.target.Linked = false

	m, err := e.svc.UpdateProfile(ctx, principal(e.manager), e.target.ID, ProfileChange{
		Nickname: ptr(" ปิ่น "),
		PartIDs:  ptr([]uuid.UUID{partVocal}),
	})
	require.NoError(t, err)

	assert.Equal(t, "ปิ่น", m.Nickname)
	assert.Equal(t, "Name 6610000003", m.Name, "fields not sent stay the same")
	assert.Equal(t, "6610000003", m.StudentID)
	assert.Equal(t, []PartRef{{partVocal, "Vocal"}}, m.Parts)
}

func TestUpdateStudentIDOnlyBeforeLinking(t *testing.T) {
	e := newEnv()

	// Linked: the student ID is locked.
	_, err := e.svc.UpdateProfile(ctx, principal(e.manager), e.target.ID, ProfileChange{StudentID: ptr("6610000099")})
	assert.ErrorIs(t, err, ErrStudentIDLocked)
	assert.Equal(t, "6610000003", e.get(e.target.ID).StudentID)

	// Sending the same student ID is not a change, so it is allowed.
	_, err = e.svc.UpdateProfile(ctx, principal(e.manager), e.target.ID, ProfileChange{
		StudentID: ptr("6610000003"), Name: ptr("New Name"),
	})
	require.NoError(t, err)

	// Not linked yet: a typo in the student ID can be fixed.
	e.store.members[e.target.ID].Linked = false
	m, err := e.svc.UpdateProfile(ctx, principal(e.manager), e.target.ID, ProfileChange{StudentID: ptr("6610000099")})
	require.NoError(t, err)
	assert.Equal(t, "6610000099", m.StudentID)
}

func TestUpdateProfileRejects(t *testing.T) {
	tests := []struct {
		name    string
		actor   func(*env) auth.Principal
		target  func(*env) uuid.UUID
		change  ProfileChange
		wantErr error
	}{
		{"member", func(e *env) auth.Principal { return principal(e.target) }, nil, ProfileChange{Name: ptr("X")}, auth.ErrForbidden},
		{"unknown member", nil, func(*env) uuid.UUID { return uuid.New() }, ProfileChange{Name: ptr("X")}, ErrNotFound},
		{"unknown part", nil, nil, ProfileChange{Name: ptr("Changed"), PartIDs: ptr([]uuid.UUID{uuid.New()})}, ErrUnknownPart},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			actor := principal(e.manager)
			if tt.actor != nil {
				actor = tt.actor(e)
			}
			target := e.target.ID
			if tt.target != nil {
				target = tt.target(e)
			}
			_, err := e.svc.UpdateProfile(ctx, actor, target, tt.change)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, "Name 6610000003", e.get(e.target.ID).Name, "rolled back")
		})
	}

	t.Run("empty change", func(t *testing.T) {
		e := newEnv()
		_, err := e.svc.UpdateProfile(ctx, principal(e.manager), e.target.ID, ProfileChange{})
		var verr *ValidationError
		assert.ErrorAs(t, err, &verr)
	})
}

// --- ChangeRole ---

func TestChangeRole(t *testing.T) {
	tests := []struct {
		name    string
		actor   func(*env) *Member
		target  func(*env) *Member
		to      auth.Role
		wantErr error
	}{
		{"manager appoints manager", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.target }, auth.RoleManager, nil},
		{"manager removes another manager (handover)", func(e *env) *Member { return e.manager },
			func(e *env) *Member { e.target.Role = auth.RoleManager; return e.target }, auth.RoleMember, nil},
		{"manager steps down", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.manager }, auth.RoleMember, nil},
		{"admin grants admin", func(e *env) *Member { return e.admin }, func(e *env) *Member { return e.target }, auth.RoleAdmin, nil},
		{"manager cannot grant admin", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.target }, auth.RoleAdmin, auth.ErrForbidden},
		{"manager cannot demote admin", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.admin }, auth.RoleMember, auth.ErrForbidden},
		{"member cannot appoint", func(e *env) *Member { return e.target }, func(e *env) *Member { return e.target }, auth.RoleManager, auth.ErrForbidden},
		{"last admin cannot step down", func(e *env) *Member { return e.admin }, func(e *env) *Member { return e.admin }, auth.RoleManager, ErrLastAdmin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			target := tt.target(e)
			before := target.Role

			m, err := e.svc.ChangeRole(ctx, principal(tt.actor(e)), target.ID, tt.to)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, before, e.get(target.ID).Role)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.to, m.Role)
			assert.Empty(t, e.revoker.revoked, "a role change does not sign anyone out")
		})
	}
}

func TestAdminCanStepDownWhenAnotherAdminExists(t *testing.T) {
	e := newEnv()
	e.manager.Role = auth.RoleAdmin

	m, err := e.svc.ChangeRole(ctx, principal(e.admin), e.admin.ID, auth.RoleMember)
	require.NoError(t, err)
	assert.Equal(t, auth.RoleMember, m.Role)
}

func TestInactiveAdminDoesNotCountAsTheOtherAdmin(t *testing.T) {
	e := newEnv()
	e.manager.Role = auth.RoleAdmin
	e.manager.Status = StatusAlumni

	_, err := e.svc.ChangeRole(ctx, principal(e.admin), e.admin.ID, auth.RoleMember)
	assert.ErrorIs(t, err, ErrLastAdmin)
}

func TestChangeRoleUsesRoleFromDatabase(t *testing.T) {
	e := newEnv()
	stale := principal(e.manager) // token still says MANAGER
	e.manager.Role = auth.RoleMember

	_, err := e.svc.ChangeRole(ctx, stale, e.target.ID, auth.RoleManager)
	assert.ErrorIs(t, err, auth.ErrForbidden)
}

func TestChangeRoleRejectsUnknownRole(t *testing.T) {
	e := newEnv()
	_, err := e.svc.ChangeRole(ctx, principal(e.admin), e.target.ID, auth.Role("OWNER"))
	var verr *ValidationError
	assert.ErrorAs(t, err, &verr)
	assert.Zero(t, e.store.txCount)
}

// --- ChangeStatus ---

func TestChangeStatusToAlumniEndsSessions(t *testing.T) {
	e := newEnv()

	m, err := e.svc.ChangeStatus(ctx, principal(e.manager), e.target.ID, StatusAlumni)
	require.NoError(t, err)

	assert.Equal(t, StatusAlumni, m.Status)
	assert.Equal(t, []uuid.UUID{e.target.ID}, e.revoker.revoked)
}

func TestReactivateDoesNotRevoke(t *testing.T) {
	e := newEnv()
	e.target.Status = StatusInactive

	m, err := e.svc.ChangeStatus(ctx, principal(e.manager), e.target.ID, StatusActive)
	require.NoError(t, err)
	assert.Equal(t, StatusActive, m.Status)
	assert.True(t, m.Linked, "the linked Google account is kept, so the member can sign in again")
	assert.Empty(t, e.revoker.revoked)
}

func TestChangeStatusSucceedsWhenRevokeFails(t *testing.T) {
	e := newEnv()
	e.revoker.err = errors.New("db hiccup")

	_, err := e.svc.ChangeStatus(ctx, principal(e.manager), e.target.ID, StatusInactive)
	require.NoError(t, err, "the status is saved; sessions still die at their next refresh")
	assert.Equal(t, StatusInactive, e.get(e.target.ID).Status)
}

func TestChangeStatusRejects(t *testing.T) {
	tests := []struct {
		name    string
		actor   func(*env) *Member
		target  func(*env) *Member
		setup   func(*env)
		to      Status
		wantErr error
	}{
		{"self", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.manager }, nil, StatusAlumni, ErrCannotChangeOwnStatus},
		{"manager cannot touch admin", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.admin }, nil, StatusInactive, auth.ErrForbidden},
		{"member", func(e *env) *Member { return e.target }, func(e *env) *Member { return e.manager }, nil, StatusInactive, auth.ErrForbidden},
		{"inactive manager", func(e *env) *Member { return e.manager }, func(e *env) *Member { return e.target },
			func(e *env) { e.manager.Status = StatusInactive }, StatusInactive, auth.ErrForbidden},
		{"unknown member", func(e *env) *Member { return e.manager }, func(*env) *Member { return &Member{ID: uuid.New()} }, nil, StatusInactive, ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			if tt.setup != nil {
				tt.setup(e)
			}
			_, err := e.svc.ChangeStatus(ctx, principal(tt.actor(e)), tt.target(e).ID, tt.to)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, e.revoker.revoked)
		})
	}

	t.Run("unknown status", func(t *testing.T) {
		e := newEnv()
		_, err := e.svc.ChangeStatus(ctx, principal(e.manager), e.target.ID, Status("DELETED"))
		var verr *ValidationError
		assert.ErrorAs(t, err, &verr)
	})
}

func TestAdminDeactivatesAnotherAdmin(t *testing.T) {
	e := newEnv()
	e.manager.Role = auth.RoleAdmin

	_, err := e.svc.ChangeStatus(ctx, principal(e.admin), e.manager.ID, StatusInactive)
	require.NoError(t, err)
	assert.True(t, slices.Contains(e.revoker.revoked, e.manager.ID))
}

// --- UnlinkGoogle ---

func TestUnlinkGoogleByAdmin(t *testing.T) {
	e := newEnv()

	require.NoError(t, e.svc.UnlinkGoogle(ctx, principal(e.admin), e.target.ID))

	assert.False(t, e.target.Linked)
	assert.Equal(t, []uuid.UUID{e.target.ID}, e.revoker.revoked, "all sessions of the member end")
}

func TestUnlinkGoogleRechecksRoleInDatabase(t *testing.T) {
	e := newEnv()
	// Token still says ADMIN, but the account was demoted a minute ago.
	stale := principal(e.admin)
	e.admin.Role = auth.RoleManager

	err := e.svc.UnlinkGoogle(ctx, stale, e.target.ID)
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
			func(e *env) { e.admin.Status = StatusInactive }, auth.ErrForbidden},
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
			err := e.svc.UnlinkGoogle(ctx, tt.actor(e), tt.target(e))
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Empty(t, e.store.unlinked)
			assert.Empty(t, e.revoker.revoked)
		})
	}
}

func TestUnlinkGoogleReportsRevokeFailure(t *testing.T) {
	e := newEnv()
	e.revoker.err = errors.New("db down")

	err := e.svc.UnlinkGoogle(ctx, principal(e.admin), e.target.ID)
	assert.Error(t, err)
	assert.False(t, e.target.Linked, "unlink already happened; old sessions still die at their next refresh")
}

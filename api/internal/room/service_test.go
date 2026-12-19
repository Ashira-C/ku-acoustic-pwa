package room

import (
	"context"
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

// fakeStore is an in-memory store with the same unique-name rule as the
// database (case-insensitive).
type fakeStore struct {
	rooms []Room
}

func (f *fakeStore) taken(name string, except uuid.UUID) bool {
	return slices.ContainsFunc(f.rooms, func(r Room) bool {
		return r.ID != except && strings.EqualFold(r.Name, name)
	})
}

func (f *fakeStore) List(_ context.Context, includeInactive bool) ([]Room, error) {
	out := []Room{}
	for _, r := range f.rooms {
		if r.Active || includeInactive {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeStore) Create(_ context.Context, name string) (Room, error) {
	if f.taken(name, uuid.Nil) {
		return Room{}, ErrNameTaken
	}
	r := Room{ID: uuid.New(), Name: name, Active: true}
	f.rooms = append(f.rooms, r)
	return r, nil
}

func (f *fakeStore) Update(_ context.Context, id uuid.UUID, ch Change) (Room, error) {
	i := slices.IndexFunc(f.rooms, func(r Room) bool { return r.ID == id })
	if i < 0 {
		return Room{}, ErrNotFound
	}
	if ch.Name != nil {
		if f.taken(*ch.Name, id) {
			return Room{}, ErrNameTaken
		}
		f.rooms[i].Name = *ch.Name
	}
	if ch.Active != nil {
		f.rooms[i].Active = *ch.Active
	}
	return f.rooms[i], nil
}

var (
	ctx     = context.Background()
	member  = auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager = auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
	admin   = auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin}
)

func newService() (*Service, *fakeStore) {
	st := &fakeStore{}
	return NewService(st, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func ptr[T any](v T) *T { return &v }

func TestCreateRoom(t *testing.T) {
	svc, _ := newService()
	r, err := svc.Create(ctx, admin, "  ห้องซ้อม   1 ")
	require.NoError(t, err)
	assert.Equal(t, "ห้องซ้อม 1", r.Name)
	assert.True(t, r.Active)

	_, err = svc.Create(ctx, admin, "ห้องซ้อม 1")
	assert.ErrorIs(t, err, ErrNameTaken)

	var verr *ValidationError
	_, err = svc.Create(ctx, admin, "   ")
	assert.ErrorAs(t, err, &verr)
	_, err = svc.Create(ctx, admin, strings.Repeat("ก", maxNameRunes+1))
	assert.ErrorAs(t, err, &verr)

	_, err = svc.Create(ctx, manager, "Room B")
	assert.ErrorIs(t, err, auth.ErrForbidden, "only the ADMIN")
}

func TestUpdateRoom(t *testing.T) {
	svc, _ := newService()
	a, err := svc.Create(ctx, admin, "Room A")
	require.NoError(t, err)
	_, err = svc.Create(ctx, admin, "Room B")
	require.NoError(t, err)

	r, err := svc.Update(ctx, admin, a.ID, Change{Active: ptr(false)})
	require.NoError(t, err)
	assert.False(t, r.Active)
	assert.Equal(t, "Room A", r.Name, "left as it is")

	r, err = svc.Update(ctx, admin, a.ID, Change{Name: ptr(" room a "), Active: ptr(true)})
	require.NoError(t, err, "same room may change its own case")
	assert.Equal(t, "room a", r.Name)
	assert.True(t, r.Active)

	_, err = svc.Update(ctx, admin, a.ID, Change{Name: ptr("ROOM B")})
	assert.ErrorIs(t, err, ErrNameTaken)

	var verr *ValidationError
	_, err = svc.Update(ctx, admin, a.ID, Change{})
	assert.ErrorAs(t, err, &verr, "nothing to change")
	_, err = svc.Update(ctx, admin, uuid.New(), Change{Active: ptr(false)})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = svc.Update(ctx, manager, a.ID, Change{Active: ptr(false)})
	assert.ErrorIs(t, err, auth.ErrForbidden)
}

func TestListRooms(t *testing.T) {
	svc, _ := newService()
	a, err := svc.Create(ctx, admin, "Room A")
	require.NoError(t, err)
	_, err = svc.Create(ctx, admin, "Room B")
	require.NoError(t, err)
	_, err = svc.Update(ctx, admin, a.ID, Change{Active: ptr(false)})
	require.NoError(t, err)

	rooms, err := svc.List(ctx, member, false)
	require.NoError(t, err)
	require.Len(t, rooms, 1)
	assert.Equal(t, "Room B", rooms[0].Name)

	rooms, err = svc.List(ctx, manager, true)
	require.NoError(t, err)
	assert.Len(t, rooms, 2)

	_, err = svc.List(ctx, member, true)
	assert.ErrorIs(t, err, auth.ErrForbidden)
}

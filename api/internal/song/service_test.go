package song

import (
	"context"
	"io"
	"log/slog"
	"maps"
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
	bass   = Part{ID: uuid.New(), Name: "Bass"}
	parts  = []Part{vocal, guitar, bass}
)

type signupKey struct{ event, user, part uuid.UUID }

type assignKey struct{ song, user, part uuid.UUID }

// fakeStore is an in-memory store. InTx restores a snapshot when fn fails,
// like a real rollback.
type fakeStore struct {
	events  map[uuid.UUID]event.Event
	songs   map[uuid.UUID]Record
	order   []uuid.UUID // song IDs in the order they were added
	active  map[uuid.UUID]bool
	signups map[signupKey]bool
	players map[assignKey]bool
}

func (f *fakeStore) Parts(context.Context) ([]Part, error) { return parts, nil }

func (f *fakeStore) GetSong(_ context.Context, id uuid.UUID) (Record, error) {
	r, ok := f.songs[id]
	if !ok {
		return Record{}, ErrNotFound
	}
	return r, nil
}

func (f *fakeStore) ListSongs(_ context.Context, eventID uuid.UUID) ([]Record, error) {
	var out []Record
	for _, id := range f.order {
		if r, ok := f.songs[id]; ok && r.EventID == eventID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeStore) Players(_ context.Context, songIDs []uuid.UUID) ([]PlayerRow, error) {
	var out []PlayerRow
	for k := range f.players {
		if slices.Contains(songIDs, k.song) {
			status := "ACTIVE"
			if !f.active[k.user] {
				status = "INACTIVE"
			}
			out = append(out, PlayerRow{SongID: k.song, UserID: k.user, PartID: k.part, Nickname: k.user.String(), Name: "N", Status: status})
		}
	}
	slices.SortFunc(out, func(a, b PlayerRow) int { return compareStrings(a.Nickname, b.Nickname) })
	return out, nil
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	events, songs, order, players := maps.Clone(f.events), maps.Clone(f.songs), slices.Clone(f.order), maps.Clone(f.players)
	if err := fn(f); err != nil {
		f.events, f.songs, f.order, f.players = events, songs, order, players
		return err
	}
	return nil
}

func (f *fakeStore) ShareLockEvent(_ context.Context, id uuid.UUID) (event.Event, error) {
	e, ok := f.events[id]
	if !ok {
		return event.Event{}, event.ErrNotFound
	}
	return e, nil
}

func (f *fakeStore) LockEvent(ctx context.Context, id uuid.UUID) (event.Event, error) {
	return f.ShareLockEvent(ctx, id)
}

func (f *fakeStore) LockSong(ctx context.Context, id uuid.UUID) (Record, error) {
	return f.GetSong(ctx, id)
}

func (f *fakeStore) CreateSong(_ context.Context, eventID uuid.UUID, fl Fields) (Record, error) {
	r := Record{ID: uuid.New(), EventID: eventID, Title: fl.Title, Artist: fl.Artist, Important: fl.Important}
	f.songs[r.ID] = r
	f.order = append(f.order, r.ID)
	return r, nil
}

func (f *fakeStore) UpdateSong(_ context.Context, id uuid.UUID, fl Fields) error {
	r := f.songs[id]
	r.Title, r.Artist, r.Important = fl.Title, fl.Artist, fl.Important
	f.songs[id] = r
	return nil
}

func (f *fakeStore) DeleteSong(_ context.Context, id uuid.UUID) error {
	delete(f.songs, id)
	for k := range f.players { // ON DELETE CASCADE
		if k.song == id {
			delete(f.players, k)
		}
	}
	return nil
}

func (f *fakeStore) SetPublished(_ context.Context, eventID uuid.UUID, published bool) error {
	e := f.events[eventID]
	e.SongsPublishedAt = nil
	if published {
		t := now
		e.SongsPublishedAt = &t
	}
	f.events[eventID] = e
	return nil
}

func (f *fakeStore) ActiveMembers(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool)
	for _, id := range ids {
		if a, ok := f.active[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}

func (f *fakeStore) ReplacePlayers(_ context.Context, songID, eventID uuid.UUID, list []Assignment) error {
	for k := range f.players {
		if k.song == songID {
			delete(f.players, k)
		}
	}
	for _, a := range list {
		if !f.signups[signupKey{eventID, a.UserID, a.PartID}] { // the foreign key
			return ErrNotSignedUp
		}
		f.players[assignKey{songID, a.UserID, a.PartID}] = true
	}
	return nil
}

// fakeEvents mimics event.Service.Get: cancelled events are hidden from members.
type fakeEvents struct{ store *fakeStore }

func (f fakeEvents) Get(_ context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error) {
	e, ok := f.store.events[id]
	if !ok || (e.Cancelled() && !actor.Role.AtLeast(auth.RoleManager)) {
		return event.Event{}, event.ErrNotFound
	}
	return e, nil
}

var (
	ctx = context.Background()
	now = time.Date(2027, 1, 12, 9, 0, 0, 0, event.Bangkok)
)

type env struct {
	svc     *Service
	store   *fakeStore
	ev      event.Event
	member  auth.Principal // signed up as Vocal and Guitar
	manager auth.Principal // signed up as Bass
}

func newEnv() *env {
	ev := event.Event{ID: uuid.New(), Status: event.StatusActive}
	member := auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager := auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
	st := &fakeStore{
		events: map[uuid.UUID]event.Event{ev.ID: ev},
		songs:  map[uuid.UUID]Record{},
		active: map[uuid.UUID]bool{member.UserID: true, manager.UserID: true},
		signups: map[signupKey]bool{
			{ev.ID, member.UserID, vocal.ID}:  true,
			{ev.ID, member.UserID, guitar.ID}: true,
			{ev.ID, manager.UserID, bass.ID}:  true,
		},
		players: map[assignKey]bool{},
	}
	svc := NewService(st, fakeEvents{store: st}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &env{svc: svc, store: st, ev: ev, member: member, manager: manager}
}

func (e *env) cancel() {
	ev := e.store.events[e.ev.ID]
	ev.Status = event.StatusCancelled
	e.store.events[e.ev.ID] = ev
}

// addSong creates a song as the manager and returns its ID.
func (e *env) addSong(t *testing.T, title string) uuid.UUID {
	t.Helper()
	l, err := e.svc.Create(ctx, e.manager, e.ev.ID, Input{Title: title})
	require.NoError(t, err)
	return l.Songs[len(l.Songs)-1].ID
}

func (e *env) publish(t *testing.T) {
	t.Helper()
	_, err := e.svc.Publish(ctx, e.manager, e.ev.ID, true)
	require.NoError(t, err)
}

func playersOf(s Song, p Part) []uuid.UUID {
	for _, g := range s.Parts {
		if g.PartID == p.ID {
			var ids []uuid.UUID
			for _, pl := range g.Players {
				ids = append(ids, pl.UserID)
			}
			return ids
		}
	}
	return nil
}

func strPtr(s string) *string { return &s }

// --- Create / Update / Delete ---

func TestCreateCleansInput(t *testing.T) {
	e := newEnv()
	l, err := e.svc.Create(ctx, e.manager, e.ev.ID, Input{Title: "  แสงสุดท้าย  ", Artist: " ", Important: true})
	require.NoError(t, err)
	require.Len(t, l.Songs, 1)
	s := l.Songs[0]
	assert.Equal(t, "แสงสุดท้าย", s.Title)
	assert.Nil(t, s.Artist, "blank artist is NULL")
	assert.True(t, s.Important)
	assert.NotNil(t, s.Parts, "[] in JSON, not null")
	assert.Equal(t, e.ev.ID, s.EventID)
}

func TestCreateRejects(t *testing.T) {
	e := newEnv()
	var verr *ValidationError

	_, err := e.svc.Create(ctx, e.manager, e.ev.ID, Input{Title: "   "})
	assert.ErrorAs(t, err, &verr)

	_, err = e.svc.Create(ctx, e.member, e.ev.ID, Input{Title: "A"})
	assert.ErrorIs(t, err, auth.ErrForbidden)

	_, err = e.svc.Create(ctx, e.manager, uuid.New(), Input{Title: "A"})
	assert.ErrorIs(t, err, event.ErrNotFound)

	e.cancel()
	_, err = e.svc.Create(ctx, e.manager, e.ev.ID, Input{Title: "A"})
	assert.ErrorIs(t, err, event.ErrCancelled)
	assert.Empty(t, e.store.songs)
}

func TestUpdatePartial(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	_, err := e.svc.Update(ctx, e.manager, id, Change{Artist: strPtr("Bodyslam")})
	require.NoError(t, err)

	important := true
	l, err := e.svc.Update(ctx, e.manager, id, Change{Important: &important})
	require.NoError(t, err)
	s := l.Songs[0]
	assert.Equal(t, "A", s.Title, "untouched")
	require.NotNil(t, s.Artist)
	assert.Equal(t, "Bodyslam", *s.Artist)
	assert.True(t, s.Important)

	l, err = e.svc.Update(ctx, e.manager, id, Change{Artist: strPtr("")})
	require.NoError(t, err)
	assert.Nil(t, l.Songs[0].Artist, `"" clears the artist`)

	var verr *ValidationError
	_, err = e.svc.Update(ctx, e.manager, id, Change{})
	assert.ErrorAs(t, err, &verr, "nothing to change")
	_, err = e.svc.Update(ctx, e.manager, uuid.New(), Change{Title: strPtr("B")})
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestDeleteRemovesPlayers(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	_, err := e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{e.member.UserID, vocal.ID}})
	require.NoError(t, err)

	l, err := e.svc.Delete(ctx, e.manager, id)
	require.NoError(t, err)
	assert.Empty(t, l.Songs)
	assert.Empty(t, e.store.players)

	_, err = e.svc.Delete(ctx, e.manager, id)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestCancelledEventBlocksSongChanges(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	e.cancel()

	_, err := e.svc.Update(ctx, e.manager, id, Change{Title: strPtr("B")})
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.Delete(ctx, e.manager, id)
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.SetPlayers(ctx, e.manager, id, nil)
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.Publish(ctx, e.manager, e.ev.ID, true)
	assert.ErrorIs(t, err, event.ErrCancelled)

	l, err := e.svc.List(ctx, e.manager, e.ev.ID)
	require.NoError(t, err, "the team can still read it")
	assert.Len(t, l.Songs, 1)
}

// --- Players ---

func TestSetPlayersGroupsByPart(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	l, err := e.svc.SetPlayers(ctx, e.manager, id, []Assignment{
		{e.manager.UserID, bass.ID},
		{e.member.UserID, vocal.ID},
		{e.member.UserID, guitar.ID},
		{e.member.UserID, guitar.ID}, // duplicate
	})
	require.NoError(t, err)
	s := l.Songs[0]
	require.Len(t, s.Parts, 3, "only parts with players")
	assert.Equal(t, []uuid.UUID{vocal.ID, guitar.ID, bass.ID},
		[]uuid.UUID{s.Parts[0].PartID, s.Parts[1].PartID, s.Parts[2].PartID}, "club order")
	assert.Equal(t, []uuid.UUID{e.member.UserID}, playersOf(s, guitar))
	assert.Equal(t, 2, s.PeopleCount, "people, not rows")

	l, err = e.svc.SetPlayers(ctx, e.manager, id, []Assignment{})
	require.NoError(t, err)
	assert.Empty(t, l.Songs[0].Parts, "[] takes everyone off")
}

func TestSetPlayersOnlyFromSignups(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	_, err := e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{e.member.UserID, vocal.ID}})
	require.NoError(t, err)

	_, err = e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{e.member.UserID, bass.ID}})
	assert.ErrorIs(t, err, ErrNotSignedUp, "signed up, but not as bass")
	_, err = e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{uuid.New(), vocal.ID}})
	assert.ErrorIs(t, err, ErrNotSignedUp, "not a member")
	assert.Len(t, e.store.players, 1, "rolled back to the earlier players")
}

func TestSetPlayersInactiveMembers(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	_, err := e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{e.member.UserID, vocal.ID}})
	require.NoError(t, err)

	e.store.active[e.member.UserID] = false // leaves the club

	_, err = e.svc.SetPlayers(ctx, e.manager, id, []Assignment{
		{e.member.UserID, vocal.ID}, {e.manager.UserID, bass.ID},
	})
	assert.NoError(t, err, "a player already in the song may stay")

	e.store.active[e.manager.UserID] = false
	other := e.addSong(t, "B")
	_, err = e.svc.SetPlayers(ctx, e.manager, other, []Assignment{{e.manager.UserID, bass.ID}})
	assert.ErrorIs(t, err, ErrMemberInactive, "nobody inactive is added")
}

func TestSetPlayersRejects(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	var verr *ValidationError

	_, err := e.svc.SetPlayers(ctx, e.manager, id, []Assignment{{uuid.Nil, vocal.ID}})
	assert.ErrorAs(t, err, &verr)

	many := make([]Assignment, maxAssignments+1)
	for i := range many {
		many[i] = Assignment{uuid.New(), vocal.ID}
	}
	_, err = e.svc.SetPlayers(ctx, e.manager, id, many)
	assert.ErrorAs(t, err, &verr)

	_, err = e.svc.SetPlayers(ctx, e.member, id, nil)
	assert.ErrorIs(t, err, auth.ErrForbidden)
}

// --- Publishing and who sees what ---

func TestMembersSeeSongsOnlyAfterPublishing(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")

	l, err := e.svc.List(ctx, e.member, e.ev.ID)
	require.NoError(t, err)
	assert.False(t, l.Published)
	assert.Empty(t, l.Songs, "not announced yet")
	assert.NotNil(t, l.Songs, "[] in JSON, not null")
	_, err = e.svc.Get(ctx, e.member, id)
	assert.ErrorIs(t, err, ErrNotFound)

	l, err = e.svc.List(ctx, e.manager, e.ev.ID)
	require.NoError(t, err)
	assert.Len(t, l.Songs, 1, "the team sees its draft")

	e.publish(t)
	l, err = e.svc.List(ctx, e.member, e.ev.ID)
	require.NoError(t, err)
	assert.True(t, l.Published)
	require.NotNil(t, l.PublishedAt)
	assert.Len(t, l.Songs, 1)
	s, err := e.svc.Get(ctx, e.member, id)
	require.NoError(t, err)
	assert.Equal(t, "A", s.Title)

	_, err = e.svc.Publish(ctx, e.manager, e.ev.ID, false)
	require.NoError(t, err)
	_, err = e.svc.Get(ctx, e.member, id)
	assert.ErrorIs(t, err, ErrNotFound, "hidden again")
}

func TestPublishTwiceKeepsFirstTime(t *testing.T) {
	e := newEnv()
	earlier := now.Add(-time.Hour)
	ev := e.store.events[e.ev.ID]
	ev.SongsPublishedAt = &earlier // published an hour ago
	e.store.events[e.ev.ID] = ev

	l, err := e.svc.Publish(ctx, e.manager, e.ev.ID, true)
	require.NoError(t, err)
	require.NotNil(t, l.PublishedAt)
	assert.Equal(t, earlier, *l.PublishedAt, "nothing rewritten")

	_, err = e.svc.Publish(ctx, e.member, e.ev.ID, true)
	assert.ErrorIs(t, err, auth.ErrForbidden)
}

func TestSongsOfCancelledEventHiddenFromMembers(t *testing.T) {
	e := newEnv()
	id := e.addSong(t, "A")
	e.publish(t)
	e.cancel()

	_, err := e.svc.List(ctx, e.member, e.ev.ID)
	assert.ErrorIs(t, err, event.ErrNotFound)
	_, err = e.svc.Get(ctx, e.member, id)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = e.svc.Get(ctx, e.manager, id)
	assert.NoError(t, err)
}

func TestListKeepsOrderAdded(t *testing.T) {
	e := newEnv()
	e.addSong(t, "B")
	e.addSong(t, "A")
	l, err := e.svc.List(ctx, e.manager, e.ev.ID)
	require.NoError(t, err)
	require.Len(t, l.Songs, 2)
	assert.Equal(t, "B", l.Songs[0].Title)
	assert.Equal(t, "A", l.Songs[1].Title)
}

package clip

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
)

var ctx = context.Background()

// fakeStore is an in-memory store with one event and one song. InTx restores a
// snapshot when fn fails, like a real rollback.
type fakeStore struct {
	event     event.Event
	songID    uuid.UUID
	songGone  bool // deleted between reading the song and writing the clip
	clips     map[uuid.UUID]Clip
	order     []uuid.UUID
	beforeTx  func() // something another request does just before the lock
	createErr error
	comments  []Comment
	clipGone  bool // deleted between reading the clip and writing the comment
}

func (f *fakeStore) List(_ context.Context, songID uuid.UUID) ([]Clip, error) {
	out := []Clip{}
	for _, id := range f.order {
		if c, ok := f.clips[id]; ok && c.SongID == songID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeStore) Owner(_ context.Context, id uuid.UUID) (Owner, error) {
	c, ok := f.clips[id]
	if !ok {
		return Owner{}, ErrNotFound
	}
	return Owner{SongID: c.SongID, UploadedBy: c.UploadedBy.UserID}, nil
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	if f.beforeTx != nil {
		f.beforeTx()
	}
	before, comments := maps.Clone(f.clips), slices.Clone(f.comments)
	if err := fn(f); err != nil {
		f.clips, f.comments = before, comments
		return err
	}
	return nil
}

func (f *fakeStore) ShareLockEvent(_ context.Context, id uuid.UUID) (event.Event, error) {
	if id != f.event.ID {
		return event.Event{}, event.ErrNotFound
	}
	return f.event, nil
}

func (f *fakeStore) CreateLink(_ context.Context, songID, userID uuid.UUID, l LinkFields) (uuid.UUID, error) {
	if f.createErr != nil {
		return uuid.Nil, f.createErr
	}
	if f.songGone { // the foreign key
		return uuid.Nil, song.ErrNotFound
	}
	id := uuid.New()
	f.clips[id] = Clip{
		ID: id, SongID: songID, Type: TypeLink, URL: &l.URL, Note: l.Note,
		RecordedOn: l.RecordedOn, UploadedBy: Person{UserID: userID, Status: "ACTIVE"},
	}
	f.order = append(f.order, id)
	return id, nil
}

func (f *fakeStore) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := f.clips[id]; !ok {
		return ErrNotFound
	}
	delete(f.clips, id)
	return nil
}

func (f *fakeStore) Comments(_ context.Context, clipID uuid.UUID) ([]Comment, error) {
	out := []Comment{}
	for _, c := range f.comments {
		if c.ClipID == clipID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeStore) comment(id uuid.UUID) int {
	return slices.IndexFunc(f.comments, func(c Comment) bool { return c.ID == id })
}

func (f *fakeStore) CommentOwner(_ context.Context, id uuid.UUID) (CommentOwner, error) {
	i := f.comment(id)
	if i < 0 {
		return CommentOwner{}, ErrCommentNotFound
	}
	return CommentOwner{ClipID: f.comments[i].ClipID, AuthorID: f.comments[i].Author.UserID}, nil
}

func (f *fakeStore) CreateComment(_ context.Context, clipID, userID uuid.UUID, content string) (uuid.UUID, error) {
	if f.clipGone { // the foreign key
		return uuid.Nil, ErrNotFound
	}
	c := Comment{ID: uuid.New(), ClipID: clipID, Author: Person{UserID: userID}, Content: content}
	f.comments = append(f.comments, c)
	return c.ID, nil
}

func (f *fakeStore) UpdateComment(_ context.Context, id uuid.UUID, content string) error {
	i := f.comment(id)
	if i < 0 {
		return ErrCommentNotFound
	}
	f.comments[i].Content = content
	return nil
}

func (f *fakeStore) DeleteComment(_ context.Context, id uuid.UUID) error {
	i := f.comment(id)
	if i < 0 {
		return ErrCommentNotFound
	}
	f.comments = slices.Delete(f.comments, i, i+1)
	return nil
}

// fakeSongs mimics song.Service.Get: members see a song only after the list is
// announced, and never one of a cancelled event.
type fakeSongs struct{ store *fakeStore }

func (f fakeSongs) Get(_ context.Context, actor auth.Principal, id uuid.UUID) (song.Song, error) {
	e := f.store.event
	hidden := e.Cancelled() || e.SongsPublishedAt == nil
	if id != f.store.songID || (hidden && !actor.Role.AtLeast(auth.RoleManager)) {
		return song.Song{}, song.ErrNotFound
	}
	return song.Song{ID: id, EventID: e.ID}, nil
}

type env struct {
	svc                    *Service
	store                  *fakeStore
	member, other, manager auth.Principal
}

// newEnv: an active event with an announced song list. It is already the 11th
// in Bangkok while the server's UTC clock still says the 10th.
func newEnv() *env {
	published := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	st := &fakeStore{
		event:  event.Event{ID: uuid.New(), Status: event.StatusActive, SongsPublishedAt: &published},
		songID: uuid.New(),
		clips:  map[uuid.UUID]Clip{},
	}
	svc := NewService(st, fakeSongs{st}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return time.Date(2027, 1, 10, 18, 0, 0, 0, time.UTC) }
	return &env{
		svc: svc, store: st,
		member:  auth.Principal{UserID: uuid.New(), Role: auth.RoleMember},
		other:   auth.Principal{UserID: uuid.New(), Role: auth.RoleMember},
		manager: auth.Principal{UserID: uuid.New(), Role: auth.RoleManager},
	}
}

func link() LinkInput {
	return LinkInput{URL: "https://youtu.be/abc", RecordedOn: "2027-01-09"}
}

// add adds a clip as the given member and returns its ID.
func (e *env) add(t *testing.T, actor auth.Principal) uuid.UUID {
	t.Helper()
	l, err := e.svc.AddLink(ctx, actor, e.store.songID, link())
	require.NoError(t, err)
	return l.Clips[len(l.Clips)-1].ID
}

func TestAddLink(t *testing.T) {
	e := newEnv()
	l, err := e.svc.AddLink(ctx, e.member, e.store.songID, LinkInput{
		URL: "  https://youtu.be/abc?t=10  ", Note: "  ท่อน  เเยก ", RecordedOn: "2027-01-09",
	})
	require.NoError(t, err)
	require.Len(t, l.Clips, 1)
	c := l.Clips[0]
	assert.Equal(t, e.store.songID, l.SongID)
	assert.Equal(t, TypeLink, c.Type)
	assert.Equal(t, "https://youtu.be/abc?t=10", *c.URL)
	assert.Equal(t, "ท่อน แยก", *c.Note)
	assert.Equal(t, "2027-01-09", c.RecordedOn.String())
	assert.Equal(t, e.member.UserID, c.UploadedBy.UserID, "the caller, never taken from the request")

	l, err = e.svc.AddLink(ctx, e.other, e.store.songID, link())
	require.NoError(t, err)
	assert.Len(t, l.Clips, 2, "a song has many clips, from anyone who sees it")
}

func TestLinkInputRules(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("a", maxURLBytes)
	tests := []struct {
		name  string
		edit  func(*LinkInput)
		field string // "" = accepted
	}{
		{"youtube", func(*LinkInput) {}, ""},
		{"google drive", func(in *LinkInput) { in.URL = "https://drive.google.com/file/d/1a/view?usp=sharing" }, ""},
		{"upper-case scheme", func(in *LinkInput) { in.URL = "HTTPS://youtu.be/abc" }, ""},
		{"empty url", func(in *LinkInput) { in.URL = "  " }, "url"},
		{"http", func(in *LinkInput) { in.URL = "http://youtu.be/abc" }, "url"},
		{"javascript", func(in *LinkInput) { in.URL = "javascript:alert(1)" }, "url"},
		{"no scheme", func(in *LinkInput) { in.URL = "youtu.be/abc" }, "url"},
		{"no host", func(in *LinkInput) { in.URL = "https:///abc" }, "url"},
		{"host without a dot", func(in *LinkInput) { in.URL = "https://localhost/abc" }, "url"},
		{"text after the link", func(in *LinkInput) { in.URL = "https://youtu.be/abc ท่อนแรก" }, "url"},
		{"misleading user name", func(in *LinkInput) { in.URL = "https://youtube.com@evil.example/abc" }, "url"},
		{"url too long", func(in *LinkInput) { in.URL = long }, "url"},
		{"longest note", func(in *LinkInput) { in.Note = strings.Repeat("ก", maxNoteRunes) }, ""},
		{"control characters in the note", func(in *LinkInput) { in.Note = "a\x00b" }, ""},
		{"note too long", func(in *LinkInput) { in.Note = strings.Repeat("ก", maxNoteRunes+1) }, "note"},
		{"today in Bangkok", func(in *LinkInput) { in.RecordedOn = "2027-01-11" }, ""},
		{"tomorrow", func(in *LinkInput) { in.RecordedOn = "2027-01-12" }, "recorded_on"},
		{"not a date", func(in *LinkInput) { in.RecordedOn = "11/01/2027" }, "recorded_on"},
		{"no date", func(in *LinkInput) { in.RecordedOn = "" }, "recorded_on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			in := link()
			tt.edit(&in)
			_, err := e.svc.AddLink(ctx, e.member, e.store.songID, in)
			if tt.field == "" {
				assert.NoError(t, err)
				return
			}
			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.field, verr.Field)
			assert.Empty(t, e.store.clips)
		})
	}
}

func TestWhoMayDelete(t *testing.T) {
	e := newEnv()
	id := e.add(t, e.member)

	canDelete := func(actor auth.Principal) bool {
		l, err := e.svc.List(ctx, actor, e.store.songID)
		require.NoError(t, err)
		return l.Clips[0].CanDelete
	}
	assert.True(t, canDelete(e.member), "own clip")
	assert.False(t, canDelete(e.other))
	assert.True(t, canDelete(e.manager))

	_, err := e.svc.Delete(ctx, e.other, id)
	assert.ErrorIs(t, err, auth.ErrForbidden)
	assert.Len(t, e.store.clips, 1)

	l, err := e.svc.Delete(ctx, e.member, id)
	require.NoError(t, err)
	assert.Empty(t, l.Clips)
	assert.NotNil(t, l.Clips, "[] in JSON, not null")

	_, err = e.svc.Delete(ctx, e.manager, e.add(t, e.member))
	assert.NoError(t, err, "the management team deletes anyone's clip")
	_, err = e.svc.Delete(ctx, e.manager, id)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestHiddenSongHidesClips(t *testing.T) {
	e := newEnv()
	id := e.add(t, e.member)
	e.store.event.SongsPublishedAt = nil

	_, err := e.svc.List(ctx, e.member, e.store.songID)
	assert.ErrorIs(t, err, song.ErrNotFound)
	_, err = e.svc.AddLink(ctx, e.member, e.store.songID, link())
	assert.ErrorIs(t, err, song.ErrNotFound)
	_, err = e.svc.Delete(ctx, e.member, id)
	assert.ErrorIs(t, err, ErrNotFound)

	l, err := e.svc.AddLink(ctx, e.manager, e.store.songID, link())
	require.NoError(t, err, "the team works on the list before announcing it")
	assert.Len(t, l.Clips, 2)
}

func TestCancelledEventChangesNothing(t *testing.T) {
	e := newEnv()
	id := e.add(t, e.member)
	e.store.event.Status = event.StatusCancelled

	_, err := e.svc.AddLink(ctx, e.manager, e.store.songID, link())
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.Delete(ctx, e.manager, id)
	assert.ErrorIs(t, err, event.ErrCancelled)
	assert.Len(t, e.store.clips, 1)

	l, err := e.svc.List(ctx, e.manager, e.store.songID)
	require.NoError(t, err, "the team can still look")
	assert.Len(t, l.Clips, 1)
}

// The song is read before the event is locked, so whatever another request
// changed in between must still be noticed.
func TestChangesJustBeforeTheLock(t *testing.T) {
	tests := []struct {
		name   string
		change func(*fakeStore)
		want   error
	}{
		{"event cancelled", func(f *fakeStore) { f.event.Status = event.StatusCancelled }, event.ErrCancelled},
		{"song list hidden", func(f *fakeStore) { f.event.SongsPublishedAt = nil }, song.ErrNotFound},
		{"song deleted", func(f *fakeStore) { f.songGone = true }, song.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			e.store.beforeTx = func() { tt.change(e.store) }
			_, err := e.svc.AddLink(ctx, e.member, e.store.songID, link())
			assert.ErrorIs(t, err, tt.want)
			assert.Empty(t, e.store.clips)
		})
	}
}

func TestStoreErrorIsPassedOn(t *testing.T) {
	e := newEnv()
	e.store.createErr = errors.New("database is down")
	_, err := e.svc.AddLink(ctx, e.member, e.store.songID, link())
	assert.ErrorIs(t, err, e.store.createErr)
}

func TestClipJSON(t *testing.T) {
	e := newEnv()
	e.add(t, e.member)
	l, err := e.svc.List(ctx, e.member, e.store.songID)
	require.NoError(t, err)
	b, err := json.Marshal(l.Clips[0])
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, "2027-01-09", got["recorded_on"])
	assert.Equal(t, "LINK", got["type"])
	assert.Nil(t, got["note"])
	assert.Equal(t, true, got["can_delete"])
	assert.Contains(t, got["uploaded_by"], "nickname")
}

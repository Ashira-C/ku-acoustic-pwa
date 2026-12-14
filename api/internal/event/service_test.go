package event

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// fakeStore is an in-memory store. InTx restores a snapshot when fn fails,
// like a real rollback, so tests can check that nothing was half-written.
type fakeStore struct {
	events map[uuid.UUID]Event
}

func (f *fakeStore) ListEvents(_ context.Context, status Status) ([]Event, error) {
	out := []Event{}
	for _, e := range f.events {
		if e.Status == status {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) GetEvent(_ context.Context, id uuid.UUID) (Event, error) {
	e, ok := f.events[id]
	if !ok {
		return Event{}, ErrNotFound
	}
	return e, nil
}

func (f *fakeStore) CreateEvent(_ context.Context, fl Fields) (Event, error) {
	e := Event{ID: uuid.New(), Status: StatusActive}
	e = withFields(e, fl)
	f.events[e.ID] = e
	return e, nil
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	snapshot := make(map[uuid.UUID]Event, len(f.events))
	for id, e := range f.events {
		snapshot[id] = e
	}
	if err := fn(f); err != nil {
		f.events = snapshot
		return err
	}
	return nil
}

func (f *fakeStore) LockEvent(ctx context.Context, id uuid.UUID) (Event, error) {
	return f.GetEvent(ctx, id)
}

func (f *fakeStore) UpdateEvent(_ context.Context, id uuid.UUID, fl Fields) error {
	f.events[id] = withFields(f.events[id], fl)
	return nil
}

func (f *fakeStore) SetStatus(_ context.Context, id uuid.UUID, status Status) error {
	e := f.events[id]
	e.Status = status
	f.events[id] = e
	return nil
}

func withFields(e Event, f Fields) Event {
	e.Title, e.Description, e.Location = f.Title, f.Description, f.Location
	e.RehearsalStartDate, e.DressRehearsalDate, e.PerformanceDate = f.RehearsalStartDate, f.DressRehearsalDate, f.PerformanceDate
	e.WeekendRehearsals = f.WeekendRehearsals
	e.SignupDeadline = f.SignupDeadline
	return e
}

// "Now" in every test: 1 Jan 2027, 12:00 Bangkok time.
var now = time.Date(2027, 1, 1, 12, 0, 0, 0, Bangkok)

var (
	ctx     = context.Background()
	member  = auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager = auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
)

func newService() (*Service, *fakeStore) {
	st := &fakeStore{events: map[uuid.UUID]Event{}}
	svc := NewService(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return now }
	return svc, st
}

// validInput: sign-up closes 10 Jan 23:59, rehearsals 11 Jan – 1 Feb.
func validInput() Input {
	return Input{
		Title:              "Acoustic Night",
		RehearsalStartDate: "2027-01-11",
		DressRehearsalDate: "2027-01-31",
		PerformanceDate:    "2027-02-01",
		SignupDeadline:     "2027-01-10T23:59:00+07:00",
	}
}

func ptr[T any](v T) *T { return &v }

// seed stores a valid active event and returns it.
func seed(t *testing.T, svc *Service) Event {
	t.Helper()
	e, err := svc.Create(ctx, manager, validInput())
	require.NoError(t, err)
	return e
}

func requireInvalid(t *testing.T, err error, field string) {
	t.Helper()
	var verr *ValidationError
	require.ErrorAs(t, err, &verr)
	assert.Equal(t, field, verr.Field)
}

// --- Create ---

func TestCreateEvent(t *testing.T) {
	svc, _ := newService()
	in := validInput()
	in.Title = "  Acoustic   เเสงดาว "
	in.Description = "\r\n line 1\r\nline 2  \n"
	in.Location = "   "

	e, err := svc.Create(ctx, manager, in)
	require.NoError(t, err)

	assert.Equal(t, "Acoustic แสงดาว", e.Title, "spaces cleaned, เเ fixed")
	assert.Equal(t, "line 1\nline 2", e.Description, "line breaks kept and normalized")
	assert.Nil(t, e.Location, "blank location is stored as NULL")
	assert.Equal(t, NewDate(2027, 1, 11), e.RehearsalStartDate)
	require.NotNil(t, e.DressRehearsalDate)
	assert.Equal(t, NewDate(2027, 1, 31), *e.DressRehearsalDate)
	assert.Equal(t, StatusActive, e.Status)
	assert.True(t, e.SignupOpen)
}

func TestCreateEventRejects(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(in *Input)
		field string
	}{
		{"empty title", func(in *Input) { in.Title = "  " }, "title"},
		{"long title", func(in *Input) { in.Title = string(make([]rune, 101)) }, "title"},
		{"bad date", func(in *Input) { in.RehearsalStartDate = "11/01/2027" }, "rehearsal_start_date"},
		{"missing performance date", func(in *Input) { in.PerformanceDate = "" }, "performance_date"},
		{"deadline without offset", func(in *Input) { in.SignupDeadline = "2027-01-10T23:59:00" }, "signup_deadline"},
		{"performance before rehearsals", func(in *Input) { in.PerformanceDate = "2027-01-10" }, "performance_date"},
		{"dress rehearsal before rehearsals", func(in *Input) { in.DressRehearsalDate = "2027-01-10" }, "dress_rehearsal_date"},
		{"dress rehearsal after performance", func(in *Input) { in.DressRehearsalDate = "2027-02-02" }, "dress_rehearsal_date"},
		{"deadline after rehearsals start", func(in *Input) { in.SignupDeadline = "2027-01-11T00:01:00+07:00" }, "signup_deadline"},
		// 23:30 UTC on 10 Jan is 06:30 on 11 Jan in Bangkok: too late.
		{"deadline judged in Bangkok time", func(in *Input) { in.SignupDeadline = "2027-01-10T23:30:00Z" }, "signup_deadline"},
		{"deadline in the past", func(in *Input) { in.SignupDeadline = "2027-01-01T11:59:00+07:00" }, "signup_deadline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, st := newService()
			in := validInput()
			tt.edit(&in)
			_, err := svc.Create(ctx, manager, in)
			requireInvalid(t, err, tt.field)
			assert.Empty(t, st.events, "nothing saved")
		})
	}
}

func TestCreateEventEdges(t *testing.T) {
	svc, _ := newService()

	in := validInput()
	in.SignupDeadline = "2027-01-11T00:00:00+07:00" // exactly when rehearsals start
	in.DressRehearsalDate = ""                      // optional
	in.RehearsalStartDate, in.PerformanceDate = "2027-01-11", "2027-01-11"
	e, err := svc.Create(ctx, manager, in)
	require.NoError(t, err)
	assert.Nil(t, e.DressRehearsalDate)
}

// --- List / Get ---

func TestListHidesCancelledFromMembers(t *testing.T) {
	svc, st := newService()
	active := seed(t, svc)
	cancelled := seed(t, svc)
	st.events[cancelled.ID] = Event{ID: cancelled.ID, Status: StatusCancelled}

	got, err := svc.List(ctx, member, nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, active.ID, got[0].ID)

	_, err = svc.List(ctx, member, ptr(StatusCancelled))
	assert.ErrorIs(t, err, auth.ErrForbidden)

	got, err = svc.List(ctx, manager, ptr(StatusCancelled))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, cancelled.ID, got[0].ID)

	_, err = svc.List(ctx, manager, ptr(Status("OPEN")))
	requireInvalid(t, err, "status")
}

func TestSignupOpenFollowsTheDeadline(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)

	got, err := svc.Get(ctx, member, e.ID)
	require.NoError(t, err)
	assert.True(t, got.SignupOpen)

	svc.now = func() time.Time { return e.SignupDeadline }
	got, err = svc.Get(ctx, member, e.ID)
	require.NoError(t, err)
	assert.False(t, got.SignupOpen, "closed at the deadline itself")
}

func TestGetCancelledEvent(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)
	_, err := svc.ChangeStatus(ctx, manager, e.ID, StatusCancelled)
	require.NoError(t, err)

	_, err = svc.Get(ctx, member, e.ID)
	assert.ErrorIs(t, err, ErrNotFound, "members cannot tell a cancelled event exists")

	got, err := svc.Get(ctx, manager, e.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, got.Status)
	assert.False(t, got.SignupOpen)

	_, err = svc.Get(ctx, manager, uuid.New())
	assert.ErrorIs(t, err, ErrNotFound)
}

// --- Update ---

func TestUpdateChangesOnlyGivenFields(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)

	got, err := svc.Update(ctx, manager, e.ID, Change{
		Location:           ptr(" ห้องซ้อม  1 "),
		DressRehearsalDate: ptr(""), // clear it
	})
	require.NoError(t, err)
	require.NotNil(t, got.Location)
	assert.Equal(t, "ห้องซ้อม 1", *got.Location)
	assert.Nil(t, got.DressRehearsalDate)
	assert.Equal(t, e.Title, got.Title)
	assert.Equal(t, e.PerformanceDate, got.PerformanceDate)
	assert.True(t, e.SignupDeadline.Equal(got.SignupDeadline))

	got, err = svc.Update(ctx, manager, e.ID, Change{Location: ptr("")})
	require.NoError(t, err)
	assert.Nil(t, got.Location, "\"\" clears the location")
}

func TestWeekendRehearsals(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)
	assert.False(t, e.WeekendRehearsals, "off by default")

	got, err := svc.Update(ctx, manager, e.ID, Change{WeekendRehearsals: ptr(true)})
	require.NoError(t, err)
	assert.True(t, got.WeekendRehearsals)

	got, err = svc.Update(ctx, manager, e.ID, Change{Title: ptr("Renamed")})
	require.NoError(t, err)
	assert.True(t, got.WeekendRehearsals, "left as it is")

	in := validInput()
	in.WeekendRehearsals = true
	created, err := svc.Create(ctx, manager, in)
	require.NoError(t, err)
	assert.True(t, created.WeekendRehearsals)
}

func TestUpdateChecksDatesAgainstSavedValues(t *testing.T) {
	svc, st := newService()
	e := seed(t, svc)

	// Performance alone moved before the saved rehearsal start.
	_, err := svc.Update(ctx, manager, e.ID, Change{
		Title:           ptr("New title"),
		PerformanceDate: ptr("2027-01-05"),
	})
	requireInvalid(t, err, "performance_date")
	assert.Equal(t, e.Title, st.events[e.ID].Title, "rolled back: nothing changed")

	// Moving rehearsals earlier than the saved deadline is caught too.
	_, err = svc.Update(ctx, manager, e.ID, Change{RehearsalStartDate: ptr("2027-01-10")})
	requireInvalid(t, err, "signup_deadline")
}

func TestUpdateCanCloseSignupEarly(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)

	got, err := svc.Update(ctx, manager, e.ID, Change{SignupDeadline: ptr(now.Format(time.RFC3339))})
	require.NoError(t, err, "a deadline in the past is allowed when editing")
	assert.False(t, got.SignupOpen)
}

func TestUpdateRejects(t *testing.T) {
	svc, _ := newService()
	e := seed(t, svc)

	_, err := svc.Update(ctx, manager, e.ID, Change{})
	requireInvalid(t, err, "body")

	_, err = svc.Update(ctx, manager, e.ID, Change{Title: ptr("")})
	requireInvalid(t, err, "title")

	_, err = svc.Update(ctx, manager, uuid.New(), Change{Title: ptr("X")})
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = svc.ChangeStatus(ctx, manager, e.ID, StatusCancelled)
	require.NoError(t, err)
	_, err = svc.Update(ctx, manager, e.ID, Change{Title: ptr("X")})
	assert.ErrorIs(t, err, ErrCancelled)
}

// --- ChangeStatus ---

func TestCancelAndRestore(t *testing.T) {
	svc, st := newService()
	e := seed(t, svc)

	got, err := svc.ChangeStatus(ctx, manager, e.ID, StatusCancelled)
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, got.Status)
	assert.Equal(t, e.Title, st.events[e.ID].Title, "soft cancel: the row stays")

	got, err = svc.ChangeStatus(ctx, manager, e.ID, StatusCancelled)
	require.NoError(t, err, "cancelling twice is harmless")
	assert.Equal(t, StatusCancelled, got.Status)

	got, err = svc.ChangeStatus(ctx, manager, e.ID, StatusActive)
	require.NoError(t, err)
	assert.Equal(t, StatusActive, got.Status)
	assert.True(t, got.SignupOpen)

	_, err = svc.ChangeStatus(ctx, manager, e.ID, Status("DELETED"))
	requireInvalid(t, err, "status")

	_, err = svc.ChangeStatus(ctx, manager, uuid.New(), StatusCancelled)
	assert.ErrorIs(t, err, ErrNotFound)
}

// --- Date ---

func TestDateIn(t *testing.T) {
	// 18:00 UTC on 31 Dec is already 1 Jan in Bangkok.
	utc := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	assert.Equal(t, NewDate(2027, 1, 1), DateIn(utc, Bangkok))
	assert.Equal(t, "2027-01-01", NewDate(2027, 1, 1).String())

	b, err := NewDate(2027, 2, 1).MarshalJSON()
	require.NoError(t, err)
	assert.Equal(t, `"2027-02-01"`, string(b))
}

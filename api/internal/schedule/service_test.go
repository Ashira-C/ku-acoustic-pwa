package schedule

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// fakeStore keeps at most one saved Settings, like the single-row table,
// and the weeks generated with their sessions. InTx restores the weeks
// when fn fails, like a rollback.
type fakeStore struct {
	saved   *Settings
	savedAt time.Time
	saves   int

	failLoad  error // LoadSettings
	failClaim error // ClaimWeek
	failMade  error // MadeWeek

	data     WeekData
	weeks    map[event.Date][]PlannedSession
	issues   map[event.Date][]Issue
	failAdd  error
	dataRead int
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	weeks, issues := maps.Clone(f.weeks), maps.Clone(f.issues)
	if err := fn(f); err != nil {
		f.weeks, f.issues = weeks, issues
		return err
	}
	return nil
}

func (f *fakeStore) AddIssues(_ context.Context, weekStart event.Date, issues []Issue) error {
	if f.issues == nil {
		f.issues = map[event.Date][]Issue{}
	}
	f.issues[weekStart] = append(f.issues[weekStart], issues...)
	return nil
}

func (f *fakeStore) MadeWeek(ctx context.Context, weekStart event.Date) (WeekSummary, bool, error) {
	if f.failMade != nil {
		return WeekSummary{}, false, f.failMade
	}
	if _, ok := f.weeks[weekStart]; !ok {
		return WeekSummary{}, false, nil
	}
	sum, err := f.WeekSummary(ctx, weekStart)
	return sum, true, err
}

// EventSessions turns the stored sessions of the event into views (names
// are left out; the repository joins them).
func (f *fakeStore) EventSessions(_ context.Context, eventID uuid.UUID, weekStart event.Date) ([]SessionView, error) {
	out := []SessionView{}
	for _, ps := range f.weeks[weekStart] {
		if ps.EventID != eventID {
			continue
		}
		out = append(out, SessionView{
			Date:    ps.Date,
			Start:   ClockTime(ps.Time.Start),
			End:     ClockTime(ps.Time.End),
			Room:    RoomRef{ID: ps.RoomID},
			Song:    SongRef{ID: ps.SongID},
			Players: ps.Players,
		})
	}
	return out, nil
}

func (f *fakeStore) WeekIssues(_ context.Context, weekStart event.Date) ([]IssueView, error) {
	out := []IssueView{}
	for _, is := range f.issues[weekStart] {
		out = append(out, IssueView{Kind: is.Kind, SongID: is.SongID, EventID: is.EventID})
	}
	return out, nil
}

func (f *fakeStore) ClaimWeek(_ context.Context, weekStart event.Date) (bool, error) {
	if f.failClaim != nil {
		return false, f.failClaim
	}
	if f.weeks == nil {
		f.weeks = map[event.Date][]PlannedSession{}
	}
	if _, ok := f.weeks[weekStart]; ok {
		return false, nil
	}
	f.weeks[weekStart] = []PlannedSession{}
	return true, nil
}

func (f *fakeStore) WeekData(context.Context, event.Date) (WeekData, error) {
	f.dataRead++
	return f.data, nil
}

func (f *fakeStore) AddSessions(_ context.Context, weekStart event.Date, ss []PlannedSession) error {
	if f.failAdd != nil {
		return f.failAdd
	}
	f.weeks[weekStart] = append(f.weeks[weekStart], ss...)
	return nil
}

func (f *fakeStore) WeekSummary(_ context.Context, weekStart event.Date) (WeekSummary, error) {
	return WeekSummary{
		WeekStart:   weekStart,
		GeneratedAt: time.Unix(0, 0),
		Sessions:    len(f.weeks[weekStart]),
		Issues:      len(f.issues[weekStart]),
	}, nil
}

func (f *fakeStore) LoadSettings(context.Context) (Settings, time.Time, bool, error) {
	if f.failLoad != nil {
		return Settings{}, time.Time{}, false, f.failLoad
	}
	if f.saved == nil {
		return Settings{}, time.Time{}, false, nil
	}
	return *f.saved, f.savedAt, true, nil
}

func (f *fakeStore) SaveSettings(_ context.Context, s Settings) (time.Time, error) {
	f.saved, f.savedAt = &s, time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	f.saves++
	return f.savedAt, nil
}

func (f *fakeStore) DeleteSettings(context.Context) error {
	f.saved = nil
	return nil
}

var (
	ctx     = context.Background()
	member  = auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager = auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
	admin   = auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin}
)

// fakeEvents applies the real visibility rule: members do not see
// cancelled events.
type fakeEvents map[uuid.UUID]event.Event

func (f fakeEvents) Get(_ context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error) {
	e, ok := f[id]
	if !ok || (e.Cancelled() && !actor.Role.AtLeast(auth.RoleManager)) {
		return event.Event{}, event.ErrNotFound
	}
	return e, nil
}

func newService() (*Service, *fakeStore) {
	svc, st, _ := newServiceWithEvents()
	return svc, st
}

func newServiceWithEvents() (*Service, *fakeStore, fakeEvents) {
	st, ev := &fakeStore{}, fakeEvents{}
	return NewService(st, ev, slog.New(slog.NewTextHandler(io.Discard, nil))), st, ev
}

func customSettings() Settings {
	s := DefaultSettings()
	s.Weights.Mark = 25
	s.Thresholds.Normal = 0.66
	s.Limits = Limits{PerWeek: 3, PerDay: 2}
	return s
}

func TestSettingsDefaultsUntilSaved(t *testing.T) {
	svc, _ := newService()

	v, err := svc.GetSettings(ctx, manager)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), v.Settings)
	assert.Equal(t, DefaultSettings(), v.Defaults)
	assert.False(t, v.Customized)
	assert.Nil(t, v.UpdatedAt)

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), cur)
}

func TestSaveSettings(t *testing.T) {
	svc, st := newService()

	v, err := svc.SaveSettings(ctx, admin, customSettings())
	require.NoError(t, err)
	assert.Equal(t, customSettings(), v.Settings)
	assert.Equal(t, DefaultSettings(), v.Defaults, "defaults stay for comparison")
	assert.True(t, v.Customized)
	require.NotNil(t, v.UpdatedAt)

	got, err := svc.GetSettings(ctx, manager)
	require.NoError(t, err)
	assert.Equal(t, v, got, "what was saved is what is read back")

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, customSettings(), cur, "the scheduler uses the saved settings")

	bad := customSettings()
	bad.Thresholds.Important = 0.9 // above normal (0.66)
	_, err = svc.SaveSettings(ctx, admin, bad)
	var verr *ValidationError
	require.ErrorAs(t, err, &verr)
	assert.Equal(t, "thresholds.important", verr.Field)
	assert.Equal(t, 1, st.saves, "nothing saved when the values are wrong")
}

func TestResetSettings(t *testing.T) {
	svc, _ := newService()
	_, err := svc.SaveSettings(ctx, admin, customSettings())
	require.NoError(t, err)

	v, err := svc.ResetSettings(ctx, admin)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), v.Settings)
	assert.False(t, v.Customized)

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), cur)

	_, err = svc.ResetSettings(ctx, admin)
	assert.NoError(t, err, "resetting again is harmless")
}

func TestSettingsRoles(t *testing.T) {
	svc, _ := newService()

	_, err := svc.GetSettings(ctx, member)
	assert.ErrorIs(t, err, auth.ErrForbidden, "members do not see the settings")
	_, err = svc.SaveSettings(ctx, manager, customSettings())
	assert.ErrorIs(t, err, auth.ErrForbidden, "only the ADMIN changes them")
	_, err = svc.ResetSettings(ctx, manager)
	assert.ErrorIs(t, err, auth.ErrForbidden, "only the ADMIN resets them")
}

// at is a Bangkok wall-clock time in the week of 2027-01-11 (a Monday).
func at(day, hour, minute int) time.Time {
	return time.Date(2027, 1, day, hour, minute, 0, 0, event.Bangkok)
}

// weekWithOneSong: one event rehearsing all week, one song of two players
// who are both free on Tuesday evening, one room.
func weekWithOneSong() WeekData {
	ev, song, a, b := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	evening := Range{hm(18, 0), hm(20, 0)}
	return WeekData{
		Events:  []EventDates{{ID: ev, RehearsalStart: date(1), Performance: date(30)}},
		Songs:   []SongToSchedule{{ID: song, EventID: ev}},
		Players: map[uuid.UUID][]uuid.UUID{song: {a, b}},
		Earlier: map[uuid.UUID]int{},
		Rooms:   []uuid.UUID{room1},
		Free: []FreeRange{
			{UserID: a, Date: date(12), Range: evening},
			{UserID: b, Date: date(12), Range: evening},
		},
	}
}

func TestGenerateWeek(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	svc.now = func() time.Time { return at(11, 6, 0) } // Monday 06:00, the job's time

	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.Equal(t, week, res.WeekStart)
	assert.Equal(t, 1, res.Sessions)

	stored := st.weeks[week]
	require.Len(t, stored, 1)
	assert.Equal(t, date(12), stored[0].Date, "Tuesday")
	assert.Equal(t, Range{hm(18, 0), hm(19, 30)}, stored[0].Time)
	assert.Len(t, stored[0].Attendees, 2)
	assert.Equal(t, room1, stored[0].RoomID)
}

func TestGenerateWeekIsIdempotent(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	svc.now = func() time.Time { return at(11, 6, 0) }
	_, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)

	svc.now = func() time.Time { return at(11, 6, 5) } // the job retried
	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.False(t, res.Created, "made already")
	assert.Equal(t, 1, res.Sessions, "reports the existing schedule")
	assert.Len(t, st.weeks[week], 1, "nothing added")
	assert.Equal(t, 1, st.dataRead, "the week is not built again")
}

func TestGenerateWeekUsesCurrentWeekInBangkok(t *testing.T) {
	svc, st := newService()
	// Sunday 23:30 in Bangkok (16:30 UTC) is still the week of the 11th.
	// Monday 00:30 in Bangkok is already the next week, although it is
	// still Sunday in UTC, and that week is not locked until 06:00.
	svc.now = func() time.Time { return at(17, 23, 30) }
	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.Equal(t, week, res.WeekStart)

	svc.now = func() time.Time { return at(18, 0, 30) }
	_, err = svc.GenerateWeek(ctx)
	assert.ErrorIs(t, err, ErrWeekNotLocked)
	assert.Len(t, st.weeks, 1)
}

func TestGenerateWeekBeforeLock(t *testing.T) {
	svc, st := newService()
	svc.now = func() time.Time { return at(11, 5, 59) } // free time can still change
	_, err := svc.GenerateWeek(ctx)
	assert.ErrorIs(t, err, ErrWeekNotLocked)
	assert.Empty(t, st.weeks)
}

func TestGenerateWeekRollsBackOnFailure(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	st.failAdd = assert.AnError
	svc.now = func() time.Time { return at(11, 6, 0) }

	_, err := svc.GenerateWeek(ctx)
	require.ErrorIs(t, err, assert.AnError)
	assert.Empty(t, st.weeks, "the week is not marked as made, so a retry starts over")

	st.failAdd = nil
	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.True(t, res.Created)
}

func TestGenerateWeekUsesSavedSettings(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	// Both players are free 17:00-21:00 on Tuesday and there are two rooms:
	// the defaults would book two sessions there, the saved settings one.
	s := DefaultSettings()
	s.Limits = Limits{PerWeek: 1, PerDay: 1}
	_, err := svc.SaveSettings(ctx, admin, s)
	require.NoError(t, err)

	st.data.Rooms = []uuid.UUID{room1, room2}
	st.data.Free[0].Range = Range{hm(17, 0), hm(21, 0)}
	st.data.Free[1].Range = Range{hm(17, 0), hm(21, 0)}
	svc.now = func() time.Time { return at(11, 6, 0) }
	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Sessions, "one a week, as saved (the default would give two)")
}

func TestGenerateWeekStoresIssues(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	st.data.Free = nil // nobody filled in this week: the song gets no session
	svc.now = func() time.Time { return at(11, 6, 0) }

	res, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Sessions)
	assert.Equal(t, 1, res.Issues)
	require.Len(t, st.issues[week], 1)
	assert.Equal(t, IssueSongUnscheduled, st.issues[week][0].Kind)
	assert.Equal(t, st.data.Songs[0].ID, *st.issues[week][0].SongID)
}

func TestWeekStatus(t *testing.T) {
	tests := []struct {
		name     string
		now      time.Time
		generate bool
		week     string
		want     WeekState
	}{
		{"Sunday before: next week not locked", at(10, 20, 0), false, "2027-01-11", WeekNotLocked},
		{"Monday 05:59: not locked", at(11, 5, 59), false, "", WeekNotLocked},
		{"Monday 06:30: job may still be running", at(11, 6, 30), false, "", WeekWaiting},
		{"Monday 07:00: should exist by now", at(11, 7, 0), false, "", WeekMissing},
		{"Thursday, never made", at(14, 12, 0), false, "", WeekMissing},
		{"made", at(11, 6, 1), true, "", WeekGenerated},
		{"any day of the week works", at(14, 12, 0), true, "2027-01-16", WeekGenerated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, st := newService()
			st.data = weekWithOneSong()
			if tt.generate {
				svc.now = func() time.Time { return at(11, 6, 0) }
				_, err := svc.GenerateWeek(ctx)
				require.NoError(t, err)
			}
			svc.now = func() time.Time { return tt.now }

			got, err := svc.WeekStatus(ctx, manager, tt.week)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.State)
			assert.Equal(t, week, got.WeekStart)
			assert.True(t, got.LocksAt.Equal(at(11, 6, 0)), "locks Monday 06:00 Bangkok")
			if tt.want == WeekGenerated {
				require.NotNil(t, got.GeneratedAt)
				assert.Equal(t, 1, got.Sessions)
			} else {
				assert.Nil(t, got.GeneratedAt)
			}
			assert.NotNil(t, got.Issues, "always a list, never null")
		})
	}
}

func TestWeekStatusListsIssues(t *testing.T) {
	svc, st := newService()
	st.data = weekWithOneSong()
	st.data.Rooms = nil
	svc.now = func() time.Time { return at(11, 6, 0) }
	_, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)

	got, err := svc.WeekStatus(ctx, manager, "")
	require.NoError(t, err)
	require.Len(t, got.Issues, 1)
	assert.Equal(t, IssueNoRooms, got.Issues[0].Kind)
}

func TestWeekStatusRules(t *testing.T) {
	svc, _ := newService()
	_, err := svc.WeekStatus(ctx, member, "")
	assert.ErrorIs(t, err, auth.ErrForbidden)

	var verr *ValidationError
	_, err = svc.WeekStatus(ctx, manager, "13/01/2027")
	require.ErrorAs(t, err, &verr)
	assert.Equal(t, "week", verr.Field)
}

func TestEventWeek(t *testing.T) {
	svc, st, evs := newServiceWithEvents()
	st.data = weekWithOneSong()
	evID := st.data.Events[0].ID
	published := at(1, 12, 0)
	evs[evID] = event.Event{ID: evID, Status: event.StatusActive, SongsPublishedAt: &published}

	// Before Monday's job: no schedule yet.
	svc.now = func() time.Time { return at(11, 5, 0) }
	w, err := svc.EventWeek(ctx, member, evID, "")
	require.NoError(t, err)
	assert.False(t, w.Generated)
	assert.Empty(t, w.Sessions)
	assert.NotNil(t, w.Sessions, "always a list, never null")

	svc.now = func() time.Time { return at(11, 6, 0) }
	_, err = svc.GenerateWeek(ctx)
	require.NoError(t, err)

	w, err = svc.EventWeek(ctx, member, evID, "2027-01-13")
	require.NoError(t, err)
	assert.True(t, w.Generated)
	assert.True(t, w.SongsPublished)
	assert.Equal(t, week, w.WeekStart)
	require.Len(t, w.Sessions, 1)
	assert.Equal(t, "18:00", w.Sessions[0].Start.String())
	assert.Equal(t, "19:30", w.Sessions[0].End.String())

	next, err := svc.EventWeek(ctx, member, evID, "2027-01-18")
	require.NoError(t, err)
	assert.False(t, next.Generated, "next week is not made yet")

	other := uuid.New()
	evs[other] = event.Event{ID: other, Status: event.StatusActive, SongsPublishedAt: &published}
	w, err = svc.EventWeek(ctx, member, other, "")
	require.NoError(t, err)
	assert.True(t, w.Generated, "the week is made for the whole club")
	assert.Empty(t, w.Sessions, "but nothing for this event")
}

func TestEventWeekVisibility(t *testing.T) {
	svc, st, evs := newServiceWithEvents()
	st.data = weekWithOneSong()
	evID := st.data.Events[0].ID
	evs[evID] = event.Event{ID: evID, Status: event.StatusActive} // songs not announced
	svc.now = func() time.Time { return at(11, 6, 0) }
	_, err := svc.GenerateWeek(ctx)
	require.NoError(t, err)

	w, err := svc.EventWeek(ctx, member, evID, "")
	require.NoError(t, err)
	assert.False(t, w.SongsPublished)
	assert.Empty(t, w.Sessions, "members wait for the announcement")

	w, err = svc.EventWeek(ctx, manager, evID, "")
	require.NoError(t, err)
	assert.Len(t, w.Sessions, 1, "the management team always sees it")

	cancelled := evs[evID]
	cancelled.Status = event.StatusCancelled
	evs[evID] = cancelled
	_, err = svc.EventWeek(ctx, member, evID, "")
	assert.ErrorIs(t, err, event.ErrNotFound)
	_, err = svc.EventWeek(ctx, member, uuid.New(), "")
	assert.ErrorIs(t, err, event.ErrNotFound)

	var verr *ValidationError
	_, err = svc.EventWeek(ctx, member, evID, "next week")
	assert.ErrorAs(t, err, &verr)
}

// A database error is passed on unchanged (the handler answers 500) and
// nothing is half written.
func TestStoreErrorsArePassedOn(t *testing.T) {
	t.Run("settings cannot be read: no schedule is made", func(t *testing.T) {
		svc, st := newService()
		st.data, st.failLoad = weekWithOneSong(), assert.AnError
		svc.now = func() time.Time { return at(11, 6, 0) }
		_, err := svc.GenerateWeek(ctx)
		assert.ErrorIs(t, err, assert.AnError)
		assert.Empty(t, st.weeks)
		_, err = svc.GetSettings(ctx, manager)
		assert.ErrorIs(t, err, assert.AnError)
	})
	t.Run("week cannot be claimed", func(t *testing.T) {
		svc, st := newService()
		st.data, st.failClaim = weekWithOneSong(), assert.AnError
		svc.now = func() time.Time { return at(11, 6, 0) }
		_, err := svc.GenerateWeek(ctx)
		assert.ErrorIs(t, err, assert.AnError)
		assert.Empty(t, st.weeks)
	})
	t.Run("week cannot be read", func(t *testing.T) {
		svc, st, evs := newServiceWithEvents()
		st.failMade = assert.AnError
		evID := uuid.New()
		evs[evID] = event.Event{ID: evID, Status: event.StatusActive}
		svc.now = func() time.Time { return at(11, 7, 0) }
		_, err := svc.WeekStatus(ctx, manager, "")
		assert.ErrorIs(t, err, assert.AnError, "not reported as MISSING when the database cannot tell")
		_, err = svc.EventWeek(ctx, manager, evID, "")
		assert.ErrorIs(t, err, assert.AnError)
	})
}

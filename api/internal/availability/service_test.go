package availability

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

type rangeKey struct {
	user uuid.UUID
	date event.Date
}

type weekKey struct {
	user uuid.UUID
	week event.Date
}

// fakeStore is an in-memory store. InTx restores a snapshot when fn fails,
// like a real rollback.
type fakeStore struct {
	windows map[uuid.UUID][]EventWindow
	ranges  map[rangeKey][]Range
	weeks   map[weekKey]time.Time
	active  map[uuid.UUID]bool
	songs   map[uuid.UUID]SongInfo
	players map[uuid.UUID][]Player
	clock   time.Time
}

func (f *fakeStore) RehearsalEvents(_ context.Context, userID uuid.UUID, from event.Date) ([]EventWindow, error) {
	var out []EventWindow
	for _, w := range f.windows[userID] {
		if !w.PerformanceDate.Before(from) {
			out = append(out, w)
		}
	}
	return out, nil
}

func (f *fakeStore) Ranges(_ context.Context, userIDs []uuid.UUID, from, to event.Date) ([]RangeRow, error) {
	var out []RangeRow
	for k, rs := range f.ranges {
		if slices.Contains(userIDs, k.user) && !k.date.Before(from) && !k.date.After(to) {
			for _, r := range rs {
				out = append(out, RangeRow{UserID: k.user, Date: k.date, Range: r})
			}
		}
	}
	slices.SortFunc(out, func(a, b RangeRow) int {
		if c := a.Date.Time().Compare(b.Date.Time()); c != 0 {
			return c
		}
		return int(a.Range.Start - b.Range.Start)
	})
	return out, nil
}

func (f *fakeStore) Submissions(_ context.Context, userIDs []uuid.UUID, weekStart event.Date) (map[uuid.UUID]time.Time, error) {
	out := map[uuid.UUID]time.Time{}
	for k, at := range f.weeks {
		if k.week == weekStart && slices.Contains(userIDs, k.user) {
			out[k.user] = at
		}
	}
	return out, nil
}

func (f *fakeStore) Song(_ context.Context, id uuid.UUID) (SongInfo, error) {
	s, ok := f.songs[id]
	if !ok {
		return SongInfo{}, ErrSongNotFound
	}
	return s, nil
}

func (f *fakeStore) SongPlayers(_ context.Context, id uuid.UUID) ([]Player, error) {
	return f.players[id], nil
}

func (f *fakeStore) InTx(_ context.Context, fn func(tx txStore) error) error {
	ranges, weeks := maps.Clone(f.ranges), maps.Clone(f.weeks)
	if err := fn(f); err != nil {
		f.ranges, f.weeks = ranges, weeks
		return err
	}
	return nil
}

func (f *fakeStore) MemberActive(_ context.Context, id uuid.UUID) (bool, error) {
	a, ok := f.active[id]
	if !ok {
		return false, auth.ErrForbidden
	}
	return a, nil
}

func (f *fakeStore) MarkSubmitted(_ context.Context, id uuid.UUID, week event.Date) (time.Time, error) {
	f.weeks[weekKey{id, week}] = f.clock
	return f.clock, nil
}

func (f *fakeStore) ReplaceRanges(_ context.Context, id uuid.UUID, from, to event.Date, days map[event.Date][]Range) error {
	for k := range f.ranges {
		if k.user == id && !k.date.Before(from) && !k.date.After(to) {
			delete(f.ranges, k)
		}
	}
	for d, rs := range days {
		if len(rs) > 0 {
			f.ranges[rangeKey{id, d}] = rs
		}
	}
	return nil
}

var ctx = context.Background()

// Weeks used in the tests (2027): 11 Jan is a Monday.
var (
	mon11 = event.NewDate(2027, 1, 11)
	mon18 = event.NewDate(2027, 1, 18)
	// "now": Sunday 10 Jan 2027, 20:00 Bangkok — the week of 11 Jan is still open.
	sundayEvening = time.Date(2027, 1, 10, 20, 0, 0, 0, event.Bangkok)
)

type env struct {
	svc     *Service
	store   *fakeStore
	member  auth.Principal
	manager auth.Principal
}

func newEnv() *env {
	member := auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager := auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
	st := &fakeStore{
		windows: map[uuid.UUID][]EventWindow{},
		ranges:  map[rangeKey][]Range{},
		weeks:   map[weekKey]time.Time{},
		active:  map[uuid.UUID]bool{member.UserID: true, manager.UserID: true},
		songs:   map[uuid.UUID]SongInfo{},
		players: map[uuid.UUID][]Player{},
		clock:   sundayEvening,
	}
	svc := NewService(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return sundayEvening }
	return &env{svc: svc, store: st, member: member, manager: manager}
}

func (e *env) at(t time.Time) { e.svc.now = func() time.Time { return t } }

func day(date string, ranges ...RangeInput) DayInput {
	return DayInput{Date: date, Ranges: ranges}
}

func r(start, end string) RangeInput { return RangeInput{Start: start, End: end} }

func clocks(rs []Range) []string {
	var out []string
	for _, x := range rs {
		out = append(out, x.Start.String()+"-"+x.End.String())
	}
	return out
}

// --- Saving and reading a week ---

func TestSaveWeekReplacesTheWholeWeek(t *testing.T) {
	e := newEnv()
	w, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-13", []DayInput{ // any day of the week
		day("2027-01-11", r("17:30", "19:00"), r("20:00", "22:00")),
		day("2027-01-12", r("18:00", "21:00")),
	})
	require.NoError(t, err)
	assert.Equal(t, mon11, w.WeekStart)
	require.Len(t, w.Days, 7, "Monday to Sunday")
	assert.Equal(t, []string{"17:30-19:00", "20:00-22:00"}, clocks(w.Days[0].Ranges))
	assert.Equal(t, []string{"18:00-21:00"}, clocks(w.Days[1].Ranges))
	assert.Empty(t, w.Days[2].Ranges, "a day not sent is not free")
	assert.NotNil(t, w.Days[2].Ranges, "[] in JSON, not null")
	require.NotNil(t, w.SubmittedAt)
	assert.False(t, w.Locked)

	w, err = e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{day("2027-01-15", r("17:00", "18:30"))})
	require.NoError(t, err)
	assert.Empty(t, w.Days[0].Ranges, "saving again replaces the week")
	assert.Equal(t, []string{"17:00-18:30"}, clocks(w.Days[4].Ranges))

	w, err = e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{})
	require.NoError(t, err)
	assert.NotNil(t, w.SubmittedAt, "busy all week is still \"sent\"")
	for _, d := range w.Days {
		assert.Empty(t, d.Ranges)
	}
}

func TestSaveWeekMergesRanges(t *testing.T) {
	e := newEnv()
	w, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{
		day("2027-01-11", r("20:00", "21:00"), r("17:00", "18:00"), r("18:00", "19:30"), r("17:30", "18:30")),
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"17:00-19:30", "20:00-21:00"}, clocks(w.Days[0].Ranges))
}

func TestSaveWeekRejects(t *testing.T) {
	e := newEnv()
	tests := map[string][]DayInput{
		"bad date":         {day("11/01/2027")},
		"outside week":     {day("2027-01-18")},
		"same day twice":   {day("2027-01-11"), day("2027-01-11")},
		"bad time":         {day("2027-01-11", r("5pm", "19:00"))},
		"not half hour":    {day("2027-01-11", r("17:15", "19:00"))},
		"too early":        {day("2027-01-11", r("05:30", "07:00"))},
		"past midnight":    {day("2027-01-11", r("23:00", "24:30"))},
		"end before start": {day("2027-01-11", r("19:00", "17:00"))},
		"empty range":      {day("2027-01-11", r("19:00", "19:00"))},
	}
	tooMany := make([]RangeInput, maxRangesPerDay+1)
	for i := range tooMany {
		tooMany[i] = r("17:00", "18:00")
	}
	tests["too many ranges"] = []DayInput{day("2027-01-11", tooMany...)}

	for name, days := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", days)
			var verr *ValidationError
			assert.ErrorAs(t, err, &verr)
		})
	}
	assert.Empty(t, e.store.weeks, "nothing saved")

	var verr *ValidationError
	_, err := e.svc.SaveMyWeek(ctx, e.member, "next week", nil)
	assert.ErrorAs(t, err, &verr)
	_, err = e.svc.SaveMyWeek(ctx, e.member, "2029-01-08", nil)
	assert.ErrorAs(t, err, &verr, "more than a year ahead")
}

func TestEndOfDayIsAllowed(t *testing.T) {
	e := newEnv()
	w, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{day("2027-01-11", r("06:00", "24:00"))})
	require.NoError(t, err)
	assert.Equal(t, []string{"06:00-24:00"}, clocks(w.Days[0].Ranges))
}

func TestWeekLocksMondayAt6(t *testing.T) {
	e := newEnv()
	_, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{day("2027-01-11", r("17:00", "18:30"))})
	require.NoError(t, err)

	e.at(time.Date(2027, 1, 11, 5, 59, 0, 0, event.Bangkok))
	_, err = e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", nil)
	assert.NoError(t, err, "05:59 Monday is still open")

	e.at(time.Date(2027, 1, 11, 6, 0, 0, 0, event.Bangkok))
	_, err = e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{})
	assert.ErrorIs(t, err, ErrWeekLocked)

	w, err := e.svc.MyWeek(ctx, e.member, "2027-01-11")
	require.NoError(t, err)
	assert.True(t, w.Locked)

	w, err = e.svc.MyWeek(ctx, e.member, "2027-01-18")
	require.NoError(t, err)
	assert.False(t, w.Locked, "next week is open")
}

func TestDefaultWeekIsThisWeekInBangkok(t *testing.T) {
	e := newEnv()
	// Sunday 17 Jan 23:30 UTC is already Monday 18 Jan in Bangkok.
	e.at(time.Date(2027, 1, 17, 23, 30, 0, 0, time.UTC))
	w, err := e.svc.MyWeek(ctx, e.member, "")
	require.NoError(t, err)
	assert.Equal(t, mon18, w.WeekStart)
}

func TestInactiveMemberCannotSave(t *testing.T) {
	e := newEnv()
	e.store.active[e.member.UserID] = false
	_, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", nil)
	assert.ErrorIs(t, err, ErrMemberInactive)

	_, err = e.svc.SaveMyWeek(ctx, auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}, "2027-01-11", nil)
	assert.ErrorIs(t, err, auth.ErrForbidden, "account gone")
	assert.Empty(t, e.store.weeks)
}

// --- Which days are required ---

func TestRequiredDays(t *testing.T) {
	e := newEnv()
	e.store.windows[e.member.UserID] = []EventWindow{
		{EventID: uuid.New(), RehearsalStartDate: event.NewDate(2027, 1, 13), PerformanceDate: event.NewDate(2027, 2, 1)},
	}
	w, err := e.svc.MyWeek(ctx, e.member, "2027-01-11")
	require.NoError(t, err)
	var required []bool
	for _, d := range w.Days {
		required = append(required, d.Required)
	}
	// Mon Tue before rehearsals start; Wed–Fri required; weekend not allowed.
	assert.Equal(t, []bool{false, false, true, true, true, false, false}, required)
	assert.Len(t, w.Events, 1)

	e.store.windows[e.member.UserID][0].WeekendRehearsals = true
	w, err = e.svc.MyWeek(ctx, e.member, "2027-01-11")
	require.NoError(t, err)
	assert.True(t, w.Days[5].Required, "Saturday, weekend rehearsals allowed")
	assert.True(t, w.Days[6].Required)
}

func TestNoEventsMeansNothingRequired(t *testing.T) {
	e := newEnv()
	w, err := e.svc.MyWeek(ctx, e.member, "2027-01-11")
	require.NoError(t, err)
	assert.NotNil(t, w.Events, "[] in JSON, not null")
	assert.Nil(t, w.SubmittedAt, "never sent")
	for _, d := range w.Days {
		assert.False(t, d.Required)
	}
}

// --- Song overview (management team) ---

func TestSongWeek(t *testing.T) {
	e := newEnv()
	songID := uuid.New()
	e.store.songs[songID] = SongInfo{ID: songID, EventID: uuid.New(), Title: "A"}
	e.store.players[songID] = []Player{
		{UserID: e.member.UserID, Nickname: "Pin"},
		{UserID: e.manager.UserID, Nickname: "Peak"},
	}
	_, err := e.svc.SaveMyWeek(ctx, e.member, "2027-01-11", []DayInput{day("2027-01-12", r("18:00", "19:30"))})
	require.NoError(t, err)

	sw, err := e.svc.SongWeek(ctx, e.manager, songID, "2027-01-14")
	require.NoError(t, err)
	assert.Equal(t, mon11, sw.WeekStart)
	require.Len(t, sw.Players, 2)
	pin, peak := sw.Players[0], sw.Players[1]
	require.NotNil(t, pin.SubmittedAt)
	assert.Equal(t, []string{"18:00-19:30"}, clocks(pin.Days[1].Ranges))
	assert.Nil(t, peak.SubmittedAt, "has not sent this week")
	require.Len(t, peak.Days, 7)
	assert.NotNil(t, peak.Days[0].Ranges)

	_, err = e.svc.SongWeek(ctx, e.member, songID, "")
	assert.ErrorIs(t, err, auth.ErrForbidden)
	_, err = e.svc.SongWeek(ctx, e.manager, uuid.New(), "")
	assert.ErrorIs(t, err, ErrSongNotFound)
}

func TestSongWeekWithoutPlayers(t *testing.T) {
	e := newEnv()
	songID := uuid.New()
	e.store.songs[songID] = SongInfo{ID: songID}
	sw, err := e.svc.SongWeek(ctx, e.manager, songID, "2027-01-11")
	require.NoError(t, err)
	assert.NotNil(t, sw.Players, "[] in JSON, not null")
	assert.Empty(t, sw.Players)
}

// --- Helpers ---

func TestMondayOf(t *testing.T) {
	for _, d := range []event.Date{mon11, event.NewDate(2027, 1, 14), event.NewDate(2027, 1, 17)} {
		assert.Equal(t, mon11, mondayOf(d), d.String())
	}
	assert.Equal(t, mon18, mondayOf(mon18))
}

func TestClockJSON(t *testing.T) {
	b, err := Range{Start: 17*60 + 30, End: 24 * 60}.Start.MarshalJSON()
	require.NoError(t, err)
	assert.Equal(t, `"17:30"`, string(b))
	assert.Equal(t, "24:00", Clock(24*60).String())
}

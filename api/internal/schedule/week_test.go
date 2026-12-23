package schedule

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// 2027-01-11 is a Monday.
var week = event.NewDate(2027, 1, 11)

func date(day int) event.Date { return event.NewDate(2027, 1, day) }

func TestRehearsalDays(t *testing.T) {
	dress := date(14) // Thursday
	tests := []struct {
		name string
		e    EventDates
		want [DaysPerWeek]bool
	}{
		{
			"whole week inside the rehearsal dates, weekdays only",
			EventDates{RehearsalStart: date(1), Performance: date(30)},
			[DaysPerWeek]bool{true, true, true, true, true, false, false},
		},
		{
			"weekend rehearsals allowed",
			EventDates{RehearsalStart: date(1), Performance: date(30), WeekendRehearsals: true},
			[DaysPerWeek]bool{true, true, true, true, true, true, true},
		},
		{
			"rehearsals start on Wednesday",
			EventDates{RehearsalStart: date(13), Performance: date(30)},
			[DaysPerWeek]bool{false, false, true, true, true, false, false},
		},
		{
			"performance on Friday: no rehearsal that day",
			EventDates{RehearsalStart: date(1), Performance: date(15)},
			[DaysPerWeek]bool{true, true, true, true, false, false, false},
		},
		{
			"dress rehearsal on Thursday is left out",
			EventDates{RehearsalStart: date(1), DressRehearsal: &dress, Performance: date(16), WeekendRehearsals: true},
			[DaysPerWeek]bool{true, true, true, false, true, false, false},
		},
		{
			"event over before the week",
			EventDates{RehearsalStart: date(1), Performance: date(11)},
			[DaysPerWeek]bool{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.e.rehearsalDays(week))
		})
	}
}

func TestBuildInput(t *testing.T) {
	ev, song, a, b := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	other := uuid.New() // song of an event that is not in the week's events
	data := WeekData{
		Events:  []EventDates{{ID: ev, RehearsalStart: date(1), Performance: date(30)}},
		Songs:   []SongToSchedule{{ID: song, EventID: ev, Important: true}, {ID: other, EventID: uuid.New()}},
		Players: map[uuid.UUID][]uuid.UUID{song: {a, b}},
		Earlier: map[uuid.UUID]int{song: 3},
		Rooms:   []uuid.UUID{room1},
		Free: []FreeRange{
			{UserID: a, Date: date(11), Range: Range{hm(18, 0), hm(20, 0)}},
			{UserID: a, Date: date(13), Range: Range{hm(17, 0), hm(19, 0)}},
			{UserID: a, Date: date(13), Range: Range{hm(20, 0), hm(22, 0)}},
			{UserID: b, Date: date(17), Range: Range{hm(9, 0), hm(12, 0)}},
			{UserID: b, Date: date(18), Range: Range{hm(9, 0), hm(12, 0)}}, // next week: ignored
		},
	}

	in := buildInput(week, data, DefaultSettings())
	require.Len(t, in.Songs, 2)
	assert.Equal(t, Song{
		ID: song, EventID: ev, Important: true, Players: []uuid.UUID{a, b},
		Days: [DaysPerWeek]bool{true, true, true, true, true}, EarlierSessions: 3,
	}, in.Songs[0])
	assert.Equal(t, [DaysPerWeek]bool{}, in.Songs[1].Days, "no event, no days")

	assert.Equal(t, []Range{{hm(18, 0), hm(20, 0)}}, in.Free[a][0], "Monday")
	assert.Equal(t, []Range{{hm(17, 0), hm(19, 0)}, {hm(20, 0), hm(22, 0)}}, in.Free[a][2], "Wednesday")
	assert.Equal(t, []Range{{hm(9, 0), hm(12, 0)}}, in.Free[b][6], "Sunday")
	assert.Equal(t, []uuid.UUID{room1}, in.Rooms)
	assert.Equal(t, DefaultSettings(), in.Settings)
}

func TestDatedSessions(t *testing.T) {
	got := datedSessions(week, []Session{{Day: 0}, {Day: 4}, {Day: 6}})
	assert.Equal(t, []event.Date{date(11), date(15), date(17)}, []event.Date{got[0].Date, got[1].Date, got[2].Date})
}

package schedule

import (
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// EventDates is an event whose songs may be rehearsed in the week.
type EventDates struct {
	ID                uuid.UUID
	RehearsalStart    event.Date
	DressRehearsal    *event.Date
	Performance       event.Date
	WeekendRehearsals bool
}

// rehearsalDays marks the days of the week (0 = Monday) on which the
// event's songs may rehearse: from the first rehearsal day up to the day
// before the performance, except the dress rehearsal (the whole show
// rehearses together that day), and Saturday and Sunday only when the
// event allows weekend rehearsals.
func (e EventDates) rehearsalDays(weekStart event.Date) [DaysPerWeek]bool {
	var days [DaysPerWeek]bool
	for i := range DaysPerWeek {
		d := addDays(weekStart, i)
		switch {
		case d.Before(e.RehearsalStart), !d.Before(e.Performance):
		case e.DressRehearsal != nil && d == *e.DressRehearsal:
		case i >= 5 && !e.WeekendRehearsals: // 5 = Saturday, 6 = Sunday
		default:
			days[i] = true
		}
	}
	return days
}

// SongToSchedule is a song of one of the week's events.
type SongToSchedule struct {
	ID        uuid.UUID
	EventID   uuid.UUID
	Important bool
}

// FreeRange is one availability range of a member.
type FreeRange struct {
	UserID uuid.UUID
	Date   event.Date
	Range  Range
}

// WeekData is everything read from the database to build one week.
type WeekData struct {
	Events []EventDates
	Songs  []SongToSchedule
	// Players: each song's active players.
	Players map[uuid.UUID][]uuid.UUID
	// Earlier: sessions each song had in earlier weeks (missing = 0).
	Earlier map[uuid.UUID]int
	// Rooms: active rooms in the order to try them (by name).
	Rooms []uuid.UUID
	// Free: the players' free time during the week, sorted and merged per
	// day as availability stores it.
	Free []FreeRange
}

// buildInput turns the week's data into the planner's input: dates become
// day numbers, and each song gets the days its event may rehearse on.
// A song of an event that is not in Events gets no days.
func buildInput(weekStart event.Date, d WeekData, s Settings) Input {
	days := make(map[uuid.UUID][DaysPerWeek]bool, len(d.Events))
	for _, e := range d.Events {
		days[e.ID] = e.rehearsalDays(weekStart)
	}

	songs := make([]Song, 0, len(d.Songs))
	for _, sg := range d.Songs {
		songs = append(songs, Song{
			ID:              sg.ID,
			EventID:         sg.EventID,
			Important:       sg.Important,
			Players:         d.Players[sg.ID],
			Days:            days[sg.EventID],
			EarlierSessions: d.Earlier[sg.ID],
		})
	}

	free := map[uuid.UUID][DaysPerWeek][]Range{}
	for _, fr := range d.Free {
		i := dayIndex(weekStart, fr.Date)
		if i < 0 || i >= DaysPerWeek {
			continue
		}
		w := free[fr.UserID]
		w[i] = append(w[i], fr.Range)
		free[fr.UserID] = w
	}

	return Input{Songs: songs, Rooms: d.Rooms, Free: free, Settings: s}
}

// PlannedSession is a booked session with its calendar date, ready to store.
type PlannedSession struct {
	Session
	Date event.Date
}

func datedSessions(weekStart event.Date, sessions []Session) []PlannedSession {
	out := make([]PlannedSession, len(sessions))
	for i, s := range sessions {
		out[i] = PlannedSession{Session: s, Date: addDays(weekStart, s.Day)}
	}
	return out
}

func addDays(d event.Date, n int) event.Date { return event.DateFromDB(d.Time().AddDate(0, 0, n)) }

// dayIndex is how many days d is after weekStart. Dates are held as
// midnight UTC, so the difference is a whole number of days.
func dayIndex(weekStart, d event.Date) int {
	return int(d.Time().Sub(weekStart.Time()) / (24 * time.Hour))
}

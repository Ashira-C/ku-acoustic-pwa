package availability

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

const (
	// Free time is entered in half hours, between 06:00 and 24:00 (wider
	// would almost surely be a typo; rehearsals are after classes).
	step        = 30
	firstMinute = 6 * 60
	lastMinute  = 24 * 60
	// More ranges than this in one day is almost surely a mistake.
	maxRangesPerDay = 12
	// Weeks can be filled in up to about a year ahead.
	maxWeeksAhead = 53
	// A week is locked when the weekly schedule is generated: Monday 06:00
	// Bangkok time (Phase 5).
	lockHour = 6
)

// Clock is a time of day in minutes after midnight, written "HH:MM" in JSON
// ("24:00" is the end of the day).
type Clock int

func (c Clock) String() string { return fmt.Sprintf("%02d:%02d", int(c)/60, int(c)%60) }

func (c Clock) MarshalJSON() ([]byte, error) { return []byte(`"` + c.String() + `"`), nil }

// parseClock reads "HH:MM" (two digits each).
func parseClock(s string) (Clock, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 24 || mm < 0 || mm > 59 || (hh == 24 && mm != 0) {
		return 0, false
	}
	return Clock(hh*60 + mm), true
}

// Range is one free stretch of a day; End is after Start.
type Range struct {
	Start Clock `json:"start"`
	End   Clock `json:"end"`
}

// Day is one day of a week as the member sees it.
type Day struct {
	Date event.Date `json:"date"`
	// Required: the day is inside the rehearsal dates of an event whose
	// announced songs the member plays in (Saturday and Sunday only for
	// events that allow weekend rehearsals).
	Required bool    `json:"required"`
	Ranges   []Range `json:"ranges"`
}

// EventWindow is an event the member must fill in free time for.
type EventWindow struct {
	EventID            uuid.UUID  `json:"event_id"`
	Title              string     `json:"title"`
	RehearsalStartDate event.Date `json:"rehearsal_start_date"`
	PerformanceDate    event.Date `json:"performance_date"`
	WeekendRehearsals  bool       `json:"weekend_rehearsals"`
}

// covers reports whether rehearsals of the event may fall on d.
func (w EventWindow) covers(d event.Date) bool {
	if d.Before(w.RehearsalStartDate) || d.After(w.PerformanceDate) {
		return false
	}
	return w.WeekendRehearsals || !isWeekend(d)
}

// Week is the caller's free time for one week (Monday to Sunday).
type Week struct {
	WeekStart event.Date `json:"week_start"`
	// Locked: the schedule for this week has been (or is being) made, so
	// the free time can no longer change.
	Locked      bool       `json:"locked"`
	SubmittedAt *time.Time `json:"submitted_at"`
	Days        []Day      `json:"days"`
	// Events lists every upcoming event the member must fill in free time
	// for, so the calendar can show how far ahead to fill in.
	Events []EventWindow `json:"events"`
}

// RangeRow is one availability_ranges row.
type RangeRow struct {
	UserID uuid.UUID
	Date   event.Date
	Range  Range
}

// Player is a member who plays in a song.
type Player struct {
	UserID   uuid.UUID `json:"user_id"`
	Nickname string    `json:"nickname"`
	Name     string    `json:"name"`
	Status   string    `json:"status"`
}

// SongInfo is the song an overview is for.
type SongInfo struct {
	ID      uuid.UUID
	EventID uuid.UUID
	Title   string
}

// PlayerWeek is one player's free time in a song overview.
type PlayerWeek struct {
	Player
	// SubmittedAt is nil while the player has not sent this week yet.
	SubmittedAt *time.Time  `json:"submitted_at"`
	Days        []DayRanges `json:"days"`
}

// DayRanges is one day's free time, without "required" (overview).
type DayRanges struct {
	Date   event.Date `json:"date"`
	Ranges []Range    `json:"ranges"`
}

// SongWeek is the management team's view: when each player of a song is
// free during one week.
type SongWeek struct {
	SongID    uuid.UUID    `json:"song_id"`
	EventID   uuid.UUID    `json:"event_id"`
	Title     string       `json:"title"`
	WeekStart event.Date   `json:"week_start"`
	Players   []PlayerWeek `json:"players"`
}

// RangeInput is a range as typed in ("HH:MM").
type RangeInput struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// DayInput is one day of a submitted week; days not sent have no free time.
type DayInput struct {
	Date   string       `json:"date"`
	Ranges []RangeInput `json:"ranges"`
}

// ValidationError tells the client which field is wrong and why.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Reason }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

func addDays(d event.Date, n int) event.Date { return event.DateFromDB(d.Time().AddDate(0, 0, n)) }

func isWeekend(d event.Date) bool {
	wd := d.Time().Weekday()
	return wd == time.Saturday || wd == time.Sunday
}

// mondayOf is the Monday of the week d falls in.
func mondayOf(d event.Date) event.Date {
	back := (int(d.Time().Weekday()) + 6) % 7 // Monday 0 ... Sunday 6
	return addDays(d, -back)
}

// lockedAt is when a week stops taking changes: Monday 06:00 Bangkok.
func lockedAt(weekStart event.Date) time.Time {
	return weekStart.StartIn(event.Bangkok).Add(lockHour * time.Hour)
}

// MondayOf and LockedAt are shared with the scheduler (Phase 5), which
// makes a week's schedule exactly when that week's free time locks.
func MondayOf(d event.Date) event.Date { return mondayOf(d) }

func LockedAt(weekStart event.Date) time.Time { return lockedAt(weekStart) }

// parseWeek reads the ?week= value (any day of the week); empty means the
// current week in Bangkok.
func parseWeek(raw string, now time.Time) (event.Date, error) {
	if strings.TrimSpace(raw) == "" {
		return mondayOf(event.DateIn(now, event.Bangkok)), nil
	}
	d, err := event.ParseDate(strings.TrimSpace(raw))
	if err != nil {
		return event.Date{}, invalid("week", "must be a date like 2027-01-11")
	}
	return mondayOf(d), nil
}

// parseDays checks a submitted week and returns each day's free time,
// sorted and with overlapping or touching ranges merged.
func parseDays(weekStart event.Date, in []DayInput) (map[event.Date][]Range, error) {
	weekEnd := addDays(weekStart, 6)
	out := make(map[event.Date][]Range, len(in))
	for _, day := range in {
		d, err := event.ParseDate(strings.TrimSpace(day.Date))
		if err != nil {
			return nil, invalid("days", "date must be like 2027-01-11")
		}
		if d.Before(weekStart) || d.After(weekEnd) {
			return nil, invalid("days", "%s is not in the week of %s", d, weekStart)
		}
		if _, dup := out[d]; dup {
			return nil, invalid("days", "%s is sent twice", d)
		}
		if len(day.Ranges) > maxRangesPerDay {
			return nil, invalid("days", "%s: at most %d ranges a day", d, maxRangesPerDay)
		}
		ranges := make([]Range, 0, len(day.Ranges))
		for _, ri := range day.Ranges {
			r, err := parseRange(ri)
			if err != nil {
				return nil, invalid("days", "%s: %s", d, err)
			}
			ranges = append(ranges, r)
		}
		out[d] = mergeRanges(ranges)
	}
	return out, nil
}

func parseRange(in RangeInput) (Range, error) {
	start, ok1 := parseClock(in.Start)
	end, ok2 := parseClock(in.End)
	switch {
	case !ok1 || !ok2:
		return Range{}, fmt.Errorf("times must be like 17:30")
	case start%step != 0 || end%step != 0:
		return Range{}, fmt.Errorf("times must be on the hour or half hour")
	case start < firstMinute || end > lastMinute:
		return Range{}, fmt.Errorf("times must be between 06:00 and 24:00")
	case start >= end:
		return Range{}, fmt.Errorf("%s-%s: end must be after start", start, end)
	}
	return Range{Start: start, End: end}, nil
}

// mergeRanges sorts ranges and joins the ones that overlap or touch
// (17:00-18:00 + 18:00-19:30 = 17:00-19:30).
func mergeRanges(in []Range) []Range {
	if len(in) == 0 {
		return []Range{}
	}
	rs := slices.Clone(in)
	slices.SortFunc(rs, func(a, b Range) int { return int(a.Start - b.Start) })
	out := []Range{rs[0]}
	for _, r := range rs[1:] {
		last := &out[len(out)-1]
		if r.Start <= last.End {
			last.End = max(last.End, r.End)
			continue
		}
		out = append(out, r)
	}
	return out
}

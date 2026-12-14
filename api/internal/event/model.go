package event

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Bangkok is the club's time zone. Thailand has no daylight saving time, so a
// fixed +07:00 zone is exact and the distroless image needs no tzdata.
var Bangkok = time.FixedZone("ICT", 7*60*60)

// Status mirrors the event_status enum. Open/closed for sign-up is not a
// status: it follows from SignupDeadline (see OpenForSignup).
type Status string

const (
	StatusActive    Status = "ACTIVE"
	StatusCancelled Status = "CANCELLED"
)

func (s Status) Valid() bool { return s == StatusActive || s == StatusCancelled }

// Date is a calendar day without a time of day, written as "YYYY-MM-DD" in
// JSON. It is held as midnight UTC, which is how pgx reads a Postgres date.
type Date struct{ t time.Time }

func NewDate(year int, month time.Month, day int) Date {
	return Date{time.Date(year, month, day, 0, 0, 0, 0, time.UTC)}
}

// DateFromDB keeps only the calendar day of a value read from a date column.
func DateFromDB(t time.Time) Date { return NewDate(t.Date()) }

// DateIn is the calendar day that t falls on in loc.
func DateIn(t time.Time, loc *time.Location) Date { return NewDate(t.In(loc).Date()) }

func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, err
	}
	return Date{t}, nil
}

func (d Date) Time() time.Time    { return d.t }
func (d Date) String() string     { return d.t.Format(time.DateOnly) }
func (d Date) Before(o Date) bool { return d.t.Before(o.t) }
func (d Date) After(o Date) bool  { return d.t.After(o.t) }
func (d Date) IsZero() bool       { return d.t.IsZero() }

// StartIn is the first instant (00:00) of the day in loc.
func (d Date) StartIn(loc *time.Location) time.Time {
	y, m, day := d.t.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, loc)
}

func (d Date) MarshalJSON() ([]byte, error) { return []byte(`"` + d.String() + `"`), nil }

// Event is an event as the API shows it.
type Event struct {
	ID                 uuid.UUID `json:"id"`
	Title              string    `json:"title"`
	Description        string    `json:"description"`
	Location           *string   `json:"location"`
	RehearsalStartDate Date      `json:"rehearsal_start_date"`
	DressRehearsalDate *Date     `json:"dress_rehearsal_date"`
	PerformanceDate    Date      `json:"performance_date"`
	SignupDeadline     time.Time `json:"signup_deadline"`
	Status             Status    `json:"status"`
	// WeekendRehearsals: the management team allows rehearsals on Saturday
	// and Sunday for this event (urgent events only; off by default).
	WeekendRehearsals bool `json:"weekend_rehearsals"`
	// SongsPublishedAt is when the song list was announced to members (nil:
	// not yet; only the management team sees the songs). Set by package song.
	SongsPublishedAt *time.Time `json:"songs_published_at"`
	// SignupOpen is worked out by the service at response time.
	SignupOpen bool `json:"signup_open"`
}

func (e Event) Cancelled() bool { return e.Status == StatusCancelled }

// OpenForSignup: members can sign up (or change or withdraw their sign-up)
// only while the event is active and the deadline has not passed.
func (e Event) OpenForSignup(now time.Time) bool {
	return e.Status == StatusActive && now.Before(e.SignupDeadline)
}

// Fields are the editable details of an event, already cleaned and parsed.
type Fields struct {
	Title              string
	Description        string
	Location           *string
	RehearsalStartDate Date
	DressRehearsalDate *Date
	PerformanceDate    Date
	SignupDeadline     time.Time
	WeekendRehearsals  bool
}

func (e Event) fields() Fields {
	return Fields{
		Title:              e.Title,
		Description:        e.Description,
		Location:           e.Location,
		RehearsalStartDate: e.RehearsalStartDate,
		DressRehearsalDate: e.DressRehearsalDate,
		PerformanceDate:    e.PerformanceDate,
		SignupDeadline:     e.SignupDeadline,
		WeekendRehearsals:  e.WeekendRehearsals,
	}
}

// Input is a new event as typed in by a manager (text from the request).
// Location and DressRehearsalDate may be empty.
type Input struct {
	Title              string
	Description        string
	Location           string
	RehearsalStartDate string
	DressRehearsalDate string
	PerformanceDate    string
	SignupDeadline     string
	WeekendRehearsals  bool
}

// Change is a partial update: nil means "leave as it is". An empty string
// clears Location and DressRehearsalDate (the only optional fields).
type Change struct {
	Title              *string
	Description        *string
	Location           *string
	RehearsalStartDate *string
	DressRehearsalDate *string
	PerformanceDate    *string
	SignupDeadline     *string
	WeekendRehearsals  *bool
}

func (c Change) empty() bool {
	return c.Title == nil && c.Description == nil && c.Location == nil &&
		c.RehearsalStartDate == nil && c.DressRehearsalDate == nil &&
		c.PerformanceDate == nil && c.SignupDeadline == nil && c.WeekendRehearsals == nil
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

const (
	maxTitleRunes       = 100
	maxDescriptionRunes = 2000
	maxLocationRunes    = 200
)

// cleanLine trims, collapses repeated spaces and fixes two "เ" typed in a row
// instead of "แ" (same rule as member names).
func cleanLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "เเ", "แ")
}

func parseTitle(raw string) (string, error) {
	s := cleanLine(raw)
	if s == "" {
		return "", invalid("title", "must not be empty")
	}
	if utf8.RuneCountInString(s) > maxTitleRunes {
		return "", invalid("title", "must be at most %d characters", maxTitleRunes)
	}
	return s, nil
}

// parseDescription keeps line breaks (it is free text) but normalizes them.
func parseDescription(raw string) (string, error) {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.TrimSpace(strings.ReplaceAll(s, "เเ", "แ"))
	if utf8.RuneCountInString(s) > maxDescriptionRunes {
		return "", invalid("description", "must be at most %d characters", maxDescriptionRunes)
	}
	return s, nil
}

// parseLocation: empty means "no location" (NULL).
func parseLocation(raw string) (*string, error) {
	s := cleanLine(raw)
	if s == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(s) > maxLocationRunes {
		return nil, invalid("location", "must be at most %d characters", maxLocationRunes)
	}
	return &s, nil
}

func parseRequiredDate(field, raw string) (Date, error) {
	d, err := ParseDate(strings.TrimSpace(raw))
	if err != nil {
		return Date{}, invalid(field, "must be a date like 2027-01-31")
	}
	return d, nil
}

// parseOptionalDate: empty means "no date" (NULL).
func parseOptionalDate(field, raw string) (*Date, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	d, err := parseRequiredDate(field, raw)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// parseDeadline needs an explicit offset (e.g. +07:00) so the instant is never
// guessed from the server's time zone.
func parseDeadline(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, invalid("signup_deadline", "must be a date and time with an offset, like 2027-01-10T23:59:00+07:00")
	}
	return t, nil
}

func (in Input) parse() (Fields, error) {
	var f Fields
	var err error
	if f.Title, err = parseTitle(in.Title); err != nil {
		return Fields{}, err
	}
	if f.Description, err = parseDescription(in.Description); err != nil {
		return Fields{}, err
	}
	if f.Location, err = parseLocation(in.Location); err != nil {
		return Fields{}, err
	}
	if f.RehearsalStartDate, err = parseRequiredDate("rehearsal_start_date", in.RehearsalStartDate); err != nil {
		return Fields{}, err
	}
	if f.DressRehearsalDate, err = parseOptionalDate("dress_rehearsal_date", in.DressRehearsalDate); err != nil {
		return Fields{}, err
	}
	if f.PerformanceDate, err = parseRequiredDate("performance_date", in.PerformanceDate); err != nil {
		return Fields{}, err
	}
	if f.SignupDeadline, err = parseDeadline(in.SignupDeadline); err != nil {
		return Fields{}, err
	}
	f.WeekendRehearsals = in.WeekendRehearsals
	return f, nil
}

// patch is a parsed Change. The set flags tell "clear it" (set, value nil)
// apart from "leave it" (not set) for the two optional fields.
type patch struct {
	title, description          *string
	locationSet                 bool
	location                    *string
	rehearsalStart, performance *Date
	dressSet                    bool
	dress                       *Date
	deadline                    *time.Time
	weekend                     *bool
}

func (c Change) parse() (patch, error) {
	var p patch
	if c.Title != nil {
		v, err := parseTitle(*c.Title)
		if err != nil {
			return patch{}, err
		}
		p.title = &v
	}
	if c.Description != nil {
		v, err := parseDescription(*c.Description)
		if err != nil {
			return patch{}, err
		}
		p.description = &v
	}
	if c.Location != nil {
		v, err := parseLocation(*c.Location)
		if err != nil {
			return patch{}, err
		}
		p.locationSet, p.location = true, v
	}
	if c.RehearsalStartDate != nil {
		v, err := parseRequiredDate("rehearsal_start_date", *c.RehearsalStartDate)
		if err != nil {
			return patch{}, err
		}
		p.rehearsalStart = &v
	}
	if c.DressRehearsalDate != nil {
		v, err := parseOptionalDate("dress_rehearsal_date", *c.DressRehearsalDate)
		if err != nil {
			return patch{}, err
		}
		p.dressSet, p.dress = true, v
	}
	if c.PerformanceDate != nil {
		v, err := parseRequiredDate("performance_date", *c.PerformanceDate)
		if err != nil {
			return patch{}, err
		}
		p.performance = &v
	}
	if c.SignupDeadline != nil {
		v, err := parseDeadline(*c.SignupDeadline)
		if err != nil {
			return patch{}, err
		}
		p.deadline = &v
	}
	p.weekend = c.WeekendRehearsals
	return p, nil
}

func (p patch) applyTo(f Fields) Fields {
	if p.title != nil {
		f.Title = *p.title
	}
	if p.description != nil {
		f.Description = *p.description
	}
	if p.locationSet {
		f.Location = p.location
	}
	if p.rehearsalStart != nil {
		f.RehearsalStartDate = *p.rehearsalStart
	}
	if p.dressSet {
		f.DressRehearsalDate = p.dress
	}
	if p.performance != nil {
		f.PerformanceDate = *p.performance
	}
	if p.deadline != nil {
		f.SignupDeadline = *p.deadline
	}
	if p.weekend != nil {
		f.WeekendRehearsals = *p.weekend
	}
	return f
}

// checkDates applies the rules between fields; it runs on the final values
// (after a patch), so a change is judged together with what is already saved.
func (f Fields) checkDates() error {
	if f.PerformanceDate.Before(f.RehearsalStartDate) {
		return invalid("performance_date", "must be on or after rehearsal_start_date")
	}
	if d := f.DressRehearsalDate; d != nil &&
		(d.Before(f.RehearsalStartDate) || d.After(f.PerformanceDate)) {
		return invalid("dress_rehearsal_date", "must be between rehearsal_start_date and performance_date")
	}
	// Sign-ups must be known before songs and rehearsals are planned.
	if f.SignupDeadline.After(f.RehearsalStartDate.StartIn(Bangkok)) {
		return invalid("signup_deadline", "must be no later than 00:00 (Bangkok time) on rehearsal_start_date")
	}
	return nil
}

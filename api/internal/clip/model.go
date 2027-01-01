package clip

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Type mirrors the practice_clip_type enum.
type Type string

const (
	TypeLink   Type = "LINK"
	TypeUpload Type = "UPLOAD"
)

// Person is who added a clip or wrote a comment. No student ID: members see it too.
type Person struct {
	UserID   uuid.UUID `json:"user_id"`
	Nickname string    `json:"nickname"`
	Name     string    `json:"name"`
	// Status is the account status now; clips and comments stay after a
	// member leaves.
	Status string `json:"status"`
}

// Clip is a practice clip as the API shows it.
type Clip struct {
	ID     uuid.UUID `json:"id"`
	SongID uuid.UUID `json:"song_id"`
	Type   Type      `json:"type"`
	URL    *string   `json:"url"`
	Note   *string   `json:"note"`
	// RecordedOn is the day the clip was recorded, not the day it was added.
	RecordedOn event.Date `json:"recorded_on"`
	UploadedBy Person     `json:"uploaded_by"`
	CreatedAt  time.Time  `json:"created_at"`
	// CommentCount lets the page show how many without loading them.
	CommentCount int `json:"comment_count"`
	// CanDelete is worked out by the service for the member who asks.
	CanDelete bool `json:"can_delete"`
}

// List is every clip of one song, newest recording first.
type List struct {
	SongID uuid.UUID `json:"song_id"`
	Clips  []Clip    `json:"clips"`
}

// Owner is what deleting a clip needs to know about it.
type Owner struct {
	SongID     uuid.UUID
	UploadedBy uuid.UUID
}

// LinkInput is a new link clip as typed in. Note may be empty.
type LinkInput struct {
	URL        string
	Note       string
	RecordedOn string
}

// LinkFields is a LinkInput already cleaned and checked.
type LinkFields struct {
	URL        string
	Note       *string
	RecordedOn event.Date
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
	maxURLBytes  = 1000
	maxNoteRunes = 200
)

// parseURL accepts any https link: the club shares clips from many sites, and
// the server never opens the link itself. https only, because the app shows it
// as something to click (no javascript:, no plain http).
func parseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", invalid("url", "must not be empty")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || strings.ContainsFunc(s, unicode.IsSpace) ||
		!strings.Contains(strings.Trim(u.Hostname(), "."), ".") {
		return "", invalid("url", "must be a full link starting with https://")
	}
	// https://youtube.com@evil.example looks like YouTube but is not.
	if u.User != nil {
		return "", invalid("url", "must not contain a user name or password")
	}
	s = u.String()
	if len(s) > maxURLBytes {
		return "", invalid("url", "must be at most %d characters", maxURLBytes)
	}
	return s, nil
}

// parseNote: empty means "no note" (NULL). Same cleaning as song titles.
func parseNote(raw string) (*string, error) {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1 // e.g. NUL, which Postgres text cannot hold
		}
		return r
	}, raw)
	s = strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "เเ", "แ")
	if s == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(s) > maxNoteRunes {
		return nil, invalid("note", "must be at most %d characters", maxNoteRunes)
	}
	return &s, nil
}

// parseRecordedOn: today is the day in Bangkok.
func parseRecordedOn(raw string, today event.Date) (event.Date, error) {
	d, err := event.ParseDate(strings.TrimSpace(raw))
	if err != nil {
		return event.Date{}, invalid("recorded_on", "must be a date like 2027-01-31")
	}
	if d.After(today) {
		return event.Date{}, invalid("recorded_on", "must not be in the future")
	}
	return d, nil
}

func (in LinkInput) parse(today event.Date) (LinkFields, error) {
	var f LinkFields
	var err error
	if f.URL, err = parseURL(in.URL); err != nil {
		return LinkFields{}, err
	}
	if f.Note, err = parseNote(in.Note); err != nil {
		return LinkFields{}, err
	}
	if f.RecordedOn, err = parseRecordedOn(in.RecordedOn, today); err != nil {
		return LinkFields{}, err
	}
	return f, nil
}

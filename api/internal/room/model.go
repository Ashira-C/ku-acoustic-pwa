package room

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Room is a rehearsal room as the API shows it.
type Room struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Active: the room can be used for new schedules. Inactive rooms are
	// kept so past schedules still show where they were.
	Active bool `json:"active"`
}

// Change is a partial update: nil means "leave as it is".
type Change struct {
	Name   *string
	Active *bool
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

const maxNameRunes = 50

// parseName trims, collapses repeated spaces and fixes two "เ" typed in a
// row instead of "แ" (same rule as member names and event titles).
func parseName(raw string) (string, error) {
	s := strings.ReplaceAll(strings.Join(strings.Fields(raw), " "), "เเ", "แ")
	if s == "" {
		return "", invalid("name", "must not be empty")
	}
	if utf8.RuneCountInString(s) > maxNameRunes {
		return "", invalid("name", "must be at most %d characters", maxNameRunes)
	}
	return s, nil
}

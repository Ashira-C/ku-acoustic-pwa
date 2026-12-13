package user

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// Status mirrors the user_status enum. Only ACTIVE members can sign in;
// INACTIVE and ALUMNI are the soft delete (rows are never removed).
type Status string

const (
	StatusActive   Status = "ACTIVE"
	StatusInactive Status = "INACTIVE"
	StatusAlumni   Status = "ALUMNI"
)

func (s Status) Valid() bool {
	return s == StatusActive || s == StatusInactive || s == StatusAlumni
}

// PartRef is a part as shown on a member.
type PartRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Member is a member account as member management sees it. It never carries
// google_sub or email: managers only need to know whether the account is linked.
type Member struct {
	ID        uuid.UUID `json:"id"`
	StudentID string    `json:"student_id"`
	Name      string    `json:"name"`
	Nickname  string    `json:"nickname"`
	Role      auth.Role `json:"role"`
	Status    Status    `json:"status"`
	Linked    bool      `json:"linked"`
	Parts     []PartRef `json:"parts"`
}

func (m Member) Active() bool { return m.Status == StatusActive }

// NewMember is what a manager types in to add a member. New members always
// start as an ACTIVE MEMBER; they sign in with Google and link by student ID.
type NewMember struct {
	StudentID string
	Name      string
	Nickname  string
	PartIDs   []uuid.UUID
}

// ProfileChange is a partial update: nil means "leave as it is".
type ProfileChange struct {
	StudentID *string
	Name      *string
	Nickname  *string
	PartIDs   *[]uuid.UUID
}

func (c ProfileChange) empty() bool {
	return c.StudentID == nil && c.Name == nil && c.Nickname == nil && c.PartIDs == nil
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
	maxNameRunes     = 100
	maxNicknameRunes = 50
)

// Same rules as the member importer, so imported and added members look alike.
var studentIDPattern = regexp.MustCompile(`^\d{10}$`)

// cleanText trims, collapses repeated spaces and fixes two "เ" typed in a row
// instead of "แ" (they look identical on screen).
func cleanText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "เเ", "แ")
}

func cleanStudentID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if !studentIDPattern.MatchString(id) {
		return "", invalid("student_id", "must be 10 digits")
	}
	return id, nil
}

func cleanName(field, raw string, max int) (string, error) {
	s := cleanText(raw)
	if s == "" {
		return "", invalid(field, "must not be empty")
	}
	if utf8.RuneCountInString(s) > max {
		return "", invalid(field, "must be at most %d characters", max)
	}
	return s, nil
}

// cleanPartIDs requires at least one part and drops duplicates. Whether each
// ID is a real part is checked by the database (foreign key).
func cleanPartIDs(ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, invalid("part_ids", "choose at least one part")
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

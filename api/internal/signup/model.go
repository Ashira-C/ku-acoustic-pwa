package signup

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Part is a club part, in display order.
type Part struct {
	ID   uuid.UUID
	Name string
}

// Row is one sign-up as read from the database (one member, one part).
type Row struct {
	UserID     uuid.UUID
	Nickname   string
	Name       string
	Status     string // the member's account status now
	PartID     uuid.UUID
	SignedUpAt time.Time
}

// Member is what a sign-up needs to know about the person signing up.
type Member struct {
	ID      uuid.UUID
	Active  bool
	PartIDs []uuid.UUID // parts in their profile
}

// Signup is one person in a part's list. There is no student ID: every
// member can see the list.
type Signup struct {
	UserID   uuid.UUID `json:"user_id"`
	Nickname string    `json:"nickname"`
	Name     string    `json:"name"`
	// Status is the account status now. A member who signed up and later left
	// the club (INACTIVE/ALUMNI) stays listed, so past events keep their history.
	Status     string    `json:"status"`
	SignedUpAt time.Time `json:"signed_up_at"`
}

type PartGroup struct {
	PartID   uuid.UUID `json:"part_id"`
	PartName string    `json:"part_name"`
	Signups  []Signup  `json:"signups"`
}

// List is the sign-up list of one event, grouped by part.
type List struct {
	EventID    uuid.UUID `json:"event_id"`
	SignupOpen bool      `json:"signup_open"`
	// Parts holds every club part in display order, empty ones too, so the
	// management team sees which parts still need people.
	Parts []PartGroup `json:"parts"`
	// PeopleCount counts people, not rows (a member in two parts counts once).
	PeopleCount int `json:"people_count"`
	// MyPartIDs are the caller's own sign-ups (empty if not signed up).
	MyPartIDs []uuid.UUID `json:"my_part_ids"`
	// ChoosablePartIDs are the parts the caller may pick when signing up: the
	// parts in their profile, plus any part they already signed up for. The
	// sign-up form ticks the profile parts for them (auto part detection).
	ChoosablePartIDs []uuid.UUID `json:"choosable_part_ids"`
}

func buildList(eventID uuid.UUID, open bool, parts []Part, rows []Row, me Member) List {
	byPart := make(map[uuid.UUID][]Signup, len(parts))
	people := make(map[uuid.UUID]bool)
	mine := make(map[uuid.UUID]bool)
	for _, r := range rows {
		byPart[r.PartID] = append(byPart[r.PartID], Signup{
			UserID: r.UserID, Nickname: r.Nickname, Name: r.Name,
			Status: r.Status, SignedUpAt: r.SignedUpAt,
		})
		people[r.UserID] = true
		if r.UserID == me.ID {
			mine[r.PartID] = true
		}
	}

	l := List{EventID: eventID, SignupOpen: open, Parts: make([]PartGroup, 0, len(parts)), PeopleCount: len(people), MyPartIDs: []uuid.UUID{}, ChoosablePartIDs: []uuid.UUID{}}
	choosable := make(map[uuid.UUID]bool, len(me.PartIDs))
	for _, id := range me.PartIDs {
		choosable[id] = true
	}
	for _, p := range parts {
		signups := byPart[p.ID]
		if signups == nil {
			signups = []Signup{} // "signups": [] in JSON, never null
		}
		l.Parts = append(l.Parts, PartGroup{PartID: p.ID, PartName: p.Name, Signups: signups})
		if mine[p.ID] {
			l.MyPartIDs = append(l.MyPartIDs, p.ID)
		}
		if mine[p.ID] || choosable[p.ID] {
			l.ChoosablePartIDs = append(l.ChoosablePartIDs, p.ID)
		}
	}
	return l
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

// cleanPartIDs requires at least one part and drops duplicates.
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

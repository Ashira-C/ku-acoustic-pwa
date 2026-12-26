package schedule

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// EventWeek is one event's rehearsal schedule for one week, as members see
// it in Event Detail.
type EventWeek struct {
	EventID   uuid.UUID  `json:"event_id"`
	WeekStart event.Date `json:"week_start"`
	// SongsPublished: members see the schedule only once the song list is
	// announced (the management team always does).
	SongsPublished bool `json:"songs_published"`
	// Generated: the week's schedule has been made (for the whole club).
	// False with no sessions means "not made (yet)"; true with no sessions
	// means "made, but nothing for this event".
	Generated   bool          `json:"generated"`
	GeneratedAt *time.Time    `json:"generated_at"`
	Sessions    []SessionView `json:"sessions"`
}

// SessionView is one booked session with the names people know.
type SessionView struct {
	ID    uuid.UUID  `json:"id"`
	Date  event.Date `json:"date"`
	Start ClockTime  `json:"start"`
	End   ClockTime  `json:"end"`
	Room  RoomRef    `json:"room"`
	Song  SongRef    `json:"song"`
	// Players: the song's active players when the schedule was made.
	Players int `json:"players"`
	// Attendees: the players booked for this session; Absent: the others,
	// who could not come (both as they were when the schedule was made).
	Attendees []Person `json:"attendees"`
	Absent    []Person `json:"absent"`
}

type RoomRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type SongRef struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	Important bool      `json:"important"`
}

// Person is a player of a session.
type Person struct {
	UserID   uuid.UUID `json:"user_id"`
	Nickname string    `json:"nickname"`
	Name     string    `json:"name"`
	// Status is the account status now (people who left stay listed).
	Status string `json:"status"`
}

// ClockTime is minutes after midnight, written "HH:MM" in JSON like the
// availability API ("24:00" is the end of the day).
type ClockTime int

func (c ClockTime) String() string { return fmt.Sprintf("%02d:%02d", int(c)/60, int(c)%60) }

func (c ClockTime) MarshalJSON() ([]byte, error) { return []byte(`"` + c.String() + `"`), nil }

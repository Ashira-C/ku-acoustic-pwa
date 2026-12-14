package song

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Part is a club part, in display order.
type Part struct {
	ID   uuid.UUID
	Name string
}

// Record is a songs row.
type Record struct {
	ID        uuid.UUID
	EventID   uuid.UUID
	Title     string
	Artist    *string
	Important bool
}

func (r Record) fields() Fields {
	return Fields{Title: r.Title, Artist: r.Artist, Important: r.Important}
}

// PlayerRow is one song assignment as read from the database.
type PlayerRow struct {
	SongID   uuid.UUID
	UserID   uuid.UUID
	PartID   uuid.UUID
	Nickname string
	Name     string
	Status   string // the member's account status now
}

// Assignment is one member playing one part in a song.
type Assignment struct {
	UserID uuid.UUID `json:"user_id"`
	PartID uuid.UUID `json:"part_id"`
}

// Player is one person in a song's part. No student ID: members see it too.
type Player struct {
	UserID   uuid.UUID `json:"user_id"`
	Nickname string    `json:"nickname"`
	Name     string    `json:"name"`
	// Status is the account status now; a player who left the club later
	// stays listed (with a badge) until the management team changes the song.
	Status string `json:"status"`
}

type PartGroup struct {
	PartID   uuid.UUID `json:"part_id"`
	PartName string    `json:"part_name"`
	Players  []Player  `json:"players"`
}

// Song is a song as the API shows it, with its players grouped by part.
type Song struct {
	ID        uuid.UUID `json:"id"`
	EventID   uuid.UUID `json:"event_id"`
	Title     string    `json:"title"`
	Artist    *string   `json:"artist"`
	Important bool      `json:"important"`
	// Parts holds only parts that have players, in club order.
	Parts []PartGroup `json:"parts"`
	// PeopleCount counts people, not rows (singer + guitarist counts once).
	PeopleCount int `json:"people_count"`
}

// List is the song list of one event.
type List struct {
	EventID     uuid.UUID  `json:"event_id"`
	Published   bool       `json:"published"`
	PublishedAt *time.Time `json:"published_at"`
	// Songs is empty for members until the list is published.
	Songs []Song `json:"songs"`
}

// buildSongs groups each song's players by part, in club order.
func buildSongs(recs []Record, parts []Part, rows []PlayerRow) []Song {
	type key struct{ song, part uuid.UUID }
	byKey := make(map[key][]Player)
	people := make(map[uuid.UUID]map[uuid.UUID]bool)
	for _, r := range rows {
		k := key{r.SongID, r.PartID}
		byKey[k] = append(byKey[k], Player{UserID: r.UserID, Nickname: r.Nickname, Name: r.Name, Status: r.Status})
		if people[r.SongID] == nil {
			people[r.SongID] = make(map[uuid.UUID]bool)
		}
		people[r.SongID][r.UserID] = true
	}

	songs := make([]Song, 0, len(recs))
	for _, rec := range recs {
		s := Song{
			ID: rec.ID, EventID: rec.EventID, Title: rec.Title, Artist: rec.Artist,
			Important: rec.Important, Parts: []PartGroup{}, PeopleCount: len(people[rec.ID]),
		}
		for _, p := range parts {
			if players := byKey[key{rec.ID, p.ID}]; len(players) > 0 {
				s.Parts = append(s.Parts, PartGroup{PartID: p.ID, PartName: p.Name, Players: players})
			}
		}
		songs = append(songs, s)
	}
	return songs
}

// Fields are the editable details of a song, already cleaned.
type Fields struct {
	Title     string
	Artist    *string
	Important bool
}

// Input is a new song as typed in by a manager. Artist may be empty.
type Input struct {
	Title     string
	Artist    string
	Important bool
}

// Change is a partial update: nil means "leave as it is"; "" clears Artist.
type Change struct {
	Title     *string
	Artist    *string
	Important *bool
}

func (c Change) empty() bool { return c.Title == nil && c.Artist == nil && c.Important == nil }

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
	maxTitleRunes  = 150
	maxArtistRunes = 100
	// A song with more than this many part slots is almost surely a mistake
	// (the whole club is a few dozen people per event).
	maxAssignments = 40
)

// cleanLine trims, collapses repeated spaces and fixes two "เ" typed in a row
// instead of "แ" (same rule as member names and event titles).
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

// parseArtist: empty means "no artist" (NULL).
func parseArtist(raw string) (*string, error) {
	s := cleanLine(raw)
	if s == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(s) > maxArtistRunes {
		return nil, invalid("artist", "must be at most %d characters", maxArtistRunes)
	}
	return &s, nil
}

func (in Input) parse() (Fields, error) {
	title, err := parseTitle(in.Title)
	if err != nil {
		return Fields{}, err
	}
	artist, err := parseArtist(in.Artist)
	if err != nil {
		return Fields{}, err
	}
	return Fields{Title: title, Artist: artist, Important: in.Important}, nil
}

// apply checks a change and puts it on top of the saved values.
func (c Change) apply(f Fields) (Fields, error) {
	if c.Title != nil {
		v, err := parseTitle(*c.Title)
		if err != nil {
			return Fields{}, err
		}
		f.Title = v
	}
	if c.Artist != nil {
		v, err := parseArtist(*c.Artist)
		if err != nil {
			return Fields{}, err
		}
		f.Artist = v
	}
	if c.Important != nil {
		f.Important = *c.Important
	}
	return f, nil
}

// cleanAssignments drops duplicates and rejects empty IDs. An empty list is
// allowed: it takes everyone off the song.
func cleanAssignments(in []Assignment) ([]Assignment, error) {
	if len(in) > maxAssignments {
		return nil, invalid("players", "must be at most %d", maxAssignments)
	}
	seen := make(map[Assignment]bool, len(in))
	out := make([]Assignment, 0, len(in))
	for _, a := range in {
		if a.UserID == uuid.Nil || a.PartID == uuid.Nil {
			return nil, invalid("players", "every player needs user_id and part_id")
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out, nil
}

package schedule

import (
	"github.com/google/uuid"
)

// IssueKind is something the management team should fix or work around by
// hand after a week's schedule is made (mirrors the schedule_issue_kind
// enum).
type IssueKind string

const (
	// IssueNoRooms: songs should rehearse this week but no room is active,
	// so nothing could be booked.
	IssueNoRooms IssueKind = "NO_ROOMS"
	// IssueSongWithoutPlayers: a song should rehearse this week but has no
	// active player.
	IssueSongWithoutPlayers IssueKind = "SONG_WITHOUT_PLAYERS"
	// IssueSongUnscheduled: a song with players got no session this week
	// (too few of them free at the same time, or the rooms were full).
	IssueSongUnscheduled IssueKind = "SONG_UNSCHEDULED"
)

// Issue is one problem found while making a week. SongID and EventID are
// nil for IssueNoRooms.
type Issue struct {
	Kind    IssueKind
	SongID  *uuid.UUID
	EventID *uuid.UUID
}

// findIssues lists what the management team should know about a planned
// week. Only songs that may rehearse this week (at least one allowed day)
// count. With no room at all, the one NO_ROOMS issue says it all and the
// songs are not listed one by one.
func findIssues(in Input, sessions []Session) []Issue {
	booked := map[uuid.UUID]bool{}
	for _, s := range sessions {
		booked[s.SongID] = true
	}

	var issues []Issue
	withPlayers := 0
	for _, sg := range in.Songs {
		if sg.Days == ([DaysPerWeek]bool{}) {
			continue // not this week
		}
		songID, eventID := sg.ID, sg.EventID
		if len(sg.Players) == 0 {
			issues = append(issues, Issue{Kind: IssueSongWithoutPlayers, SongID: &songID, EventID: &eventID})
			continue
		}
		withPlayers++
		if len(in.Rooms) > 0 && !booked[sg.ID] {
			issues = append(issues, Issue{Kind: IssueSongUnscheduled, SongID: &songID, EventID: &eventID})
		}
	}
	if withPlayers > 0 && len(in.Rooms) == 0 {
		issues = append([]Issue{{Kind: IssueNoRooms}}, issues...)
	}
	return issues
}

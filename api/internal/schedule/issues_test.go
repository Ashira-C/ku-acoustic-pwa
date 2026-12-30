package schedule

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestFindIssues(t *testing.T) {
	ev := uuid.New()
	weekdaysOnly := [DaysPerWeek]bool{true, true, true, true, true}
	booked := Song{ID: uuid.New(), EventID: ev, Players: []uuid.UUID{uuid.New()}, Days: weekdaysOnly}
	unbooked := Song{ID: uuid.New(), EventID: ev, Players: []uuid.UUID{uuid.New()}, Days: weekdaysOnly}
	noPlayers := Song{ID: uuid.New(), EventID: ev, Days: weekdaysOnly}
	notThisWeek := Song{ID: uuid.New(), EventID: ev, Players: []uuid.UUID{uuid.New()}}
	songs := []Song{booked, unbooked, noPlayers, notThisWeek}
	sessions := []Session{{SongID: booked.ID}}

	kinds := func(issues []Issue) map[IssueKind][]*uuid.UUID {
		out := map[IssueKind][]*uuid.UUID{}
		for _, is := range issues {
			out[is.Kind] = append(out[is.Kind], is.SongID)
		}
		return out
	}

	t.Run("with rooms", func(t *testing.T) {
		got := kinds(findIssues(Input{Songs: songs, Rooms: []uuid.UUID{room1}}, sessions))
		assert.Equal(t, map[IssueKind][]*uuid.UUID{
			IssueSongUnscheduled:    {&unbooked.ID},
			IssueSongWithoutPlayers: {&noPlayers.ID},
		}, got, "the booked song and the song with no day this week are fine")
	})
	t.Run("no rooms", func(t *testing.T) {
		issues := findIssues(Input{Songs: songs}, nil)
		got := kinds(issues)
		assert.Equal(t, IssueNoRooms, issues[0].Kind, "the week-wide issue comes first")
		assert.Nil(t, issues[0].SongID)
		assert.Len(t, got[IssueNoRooms], 1)
		assert.Empty(t, got[IssueSongUnscheduled], "not every song again")
		assert.Len(t, got[IssueSongWithoutPlayers], 1, "still worth fixing")
	})
	t.Run("nothing to rehearse this week", func(t *testing.T) {
		assert.Empty(t, findIssues(Input{Songs: []Song{notThisWeek}}, nil), "no rooms is no issue then")
		assert.Empty(t, findIssues(Input{}, nil))
	})
}

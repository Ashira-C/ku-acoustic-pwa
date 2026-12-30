package schedule

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// id makes a readable fixed UUID: id(1) = 00000000-0000-0000-0000-000000000001.
func id(n int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%012d", n)) }

func hm(h, m int) int { return h*60 + m }

var (
	eventA = id(900)
	eventB = id(901)
	room1  = id(801)
	room2  = id(802)

	weekdays = [DaysPerWeek]bool{true, true, true, true, true, false, false}
	mondays  = [DaysPerWeek]bool{true}
)

const monday = 0

// freeOn gives each member the same free ranges on the given days.
func freeOn(members []uuid.UUID, days []int, ranges ...Range) map[uuid.UUID][DaysPerWeek][]Range {
	out := map[uuid.UUID][DaysPerWeek][]Range{}
	for _, m := range members {
		var w [DaysPerWeek][]Range
		for _, d := range days {
			w[d] = ranges
		}
		out[m] = w
	}
	return out
}

func merge(maps ...map[uuid.UUID][DaysPerWeek][]Range) map[uuid.UUID][DaysPerWeek][]Range {
	out := map[uuid.UUID][DaysPerWeek][]Range{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func allDays() []int { return []int{0, 1, 2, 3, 4, 5, 6} }

// brief is a session without the fields a test does not look at.
type brief struct {
	song  uuid.UUID
	room  uuid.UUID
	day   int
	start int
	free  int
}

func briefs(ss []Session) []brief {
	out := make([]brief, len(ss))
	for i, s := range ss {
		out[i] = brief{s.SongID, s.RoomID, s.Day, s.Time.Start, len(s.Attendees)}
	}
	return out
}

// The example from the chat (2026-12-21): two songs of four players on a
// Monday, both free 18:00-21:00, "Ton" in both, B marked important, two rooms.
func TestPlanSharedPlayerExample(t *testing.T) {
	ton := id(1)
	aPlayers := []uuid.UUID{ton, id(2), id(3), id(4)}
	bPlayers := []uuid.UUID{ton, id(5), id(6), id(7)}
	songA := Song{ID: id(100), EventID: eventA, Players: aPlayers, Days: mondays}
	songB := Song{ID: id(101), EventID: eventA, Players: bPlayers, Days: mondays, Important: true}

	got := Plan(Input{
		Songs:    []Song{songA, songB},
		Rooms:    []uuid.UUID{room1, room2},
		Free:     freeOn(append(aPlayers, bPlayers[1:]...), []int{monday}, Range{hm(18, 0), hm(21, 0)}),
		Settings: DefaultSettings(),
	})

	// Round 1: B 18:00 (120) beats A 18:00 (110).
	// Round 2: Ton is busy until 19:30, so A 18:00 drops to 3/4 (85);
	//          A 19:30 with everyone (110) beats B again (100).
	// Round 3: B 19:30 without Ton (75) beats A 18:00 without Ton (65);
	//          it runs on from B's first session, so it must leave room 1.
	// Round 4: A 18:00 without Ton (65), in room 2 because A's own 19:30
	//          session is in room 1.
	assert.Equal(t, []brief{
		{songB.ID, room1, monday, hm(18, 0), 4},
		{songA.ID, room2, monday, hm(18, 0), 3},
		{songA.ID, room1, monday, hm(19, 30), 4},
		{songB.ID, room2, monday, hm(19, 30), 3},
	}, briefs(got))

	// Ton is in both songs and cannot be in two rooms: the two sessions
	// without him list him as absent, the others have nobody absent.
	assert.Equal(t, [][]uuid.UUID{{}, {ton}, {}, {ton}},
		[][]uuid.UUID{got[0].Absent, got[1].Absent, got[2].Absent, got[3].Absent})
	for _, s := range got {
		assert.Len(t, append(slices.Clone(s.Attendees), s.Absent...), s.Players, "every player is either attending or absent")
	}

	// Nobody is booked in two places at once.
	for i, a := range got {
		for _, b := range got[i+1:] {
			if a.Day == b.Day && a.Time.overlaps(b.Time) {
				for _, p := range a.Attendees {
					assert.NotContains(t, b.Attendees, p, "member booked twice at %d", a.Time.Start)
				}
			}
		}
	}
}

func TestPlanThreshold(t *testing.T) {
	players := []uuid.UUID{id(1), id(2), id(3), id(4)}
	evening := Range{hm(18, 0), hm(20, 0)}
	twoFree := freeOn(players[:2], []int{monday}, evening)
	threeFree := freeOn(players[:3], []int{monday}, evening)

	tests := []struct {
		name      string
		important bool
		free      map[uuid.UUID][DaysPerWeek][]Range
		want      int
	}{
		{"two of four is not enough", false, twoFree, 0},
		{"two of four is not enough for an important song either", true, twoFree, 0},
		{"three of four is enough", false, threeFree, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Plan(Input{
				Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: mondays, Important: tt.important}},
				Rooms:    []uuid.UUID{room1},
				Free:     tt.free,
				Settings: DefaultSettings(),
			})
			assert.Len(t, got, tt.want)
		})
	}
}

func TestPlanImportantSongLowerThreshold(t *testing.T) {
	players := []uuid.UUID{id(1), id(2), id(3), id(4), id(5)}
	free := freeOn(players[:3], []int{monday}, Range{hm(18, 0), hm(19, 30)}) // 3 of 5

	normal := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: mondays}},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: DefaultSettings(),
	})
	important := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: mondays, Important: true}},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: DefaultSettings(),
	})
	assert.Empty(t, normal, "3 of 5 is below 0.75")
	assert.Len(t, important, 1, "3 of 5 reaches 0.6")
}

func TestPlanSessionNeedsTheWholeHourAndAHalf(t *testing.T) {
	players := []uuid.UUID{id(1)}
	got := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: mondays}},
		Rooms:    []uuid.UUID{room1},
		Free:     freeOn(players, []int{monday}, Range{hm(18, 0), hm(19, 0)}, Range{hm(19, 30), hm(20, 30)}),
		Settings: DefaultSettings(),
	})
	assert.Empty(t, got, "two separate hours are not one 1.5-hour session")
}

func TestPlanOnlyAllowedDays(t *testing.T) {
	players := []uuid.UUID{id(1), id(2)}
	got := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: [DaysPerWeek]bool{false, false, false, false, false, true, true}}},
		Rooms:    []uuid.UUID{room1},
		Free:     freeOn(players, []int{0, 1, 2, 3, 4}, Range{hm(17, 0), hm(21, 0)}),
		Settings: DefaultSettings(),
	})
	assert.Empty(t, got, "free on weekdays only, but the event rehearses only at the weekend")
}

func TestPlanLimits(t *testing.T) {
	players := []uuid.UUID{id(1), id(2)}
	free := freeOn(players, allDays(), Range{hm(17, 0), hm(22, 0)})
	song := Song{ID: id(100), EventID: eventA, Players: players, Days: weekdays}

	t.Run("two a week by default", func(t *testing.T) {
		got := Plan(Input{Songs: []Song{song}, Rooms: []uuid.UUID{room1, room2}, Free: free, Settings: DefaultSettings()})
		assert.Len(t, got, 2)
	})
	t.Run("one a day spreads them over days", func(t *testing.T) {
		s := DefaultSettings()
		s.Limits = Limits{PerWeek: 3, PerDay: 1}
		got := Plan(Input{Songs: []Song{song}, Rooms: []uuid.UUID{room1}, Free: free, Settings: s})
		require.Len(t, got, 3)
		assert.Equal(t, []int{0, 1, 2}, []int{got[0].Day, got[1].Day, got[2].Day})
	})
}

func TestPlanBackToBackChangesRoom(t *testing.T) {
	players := []uuid.UUID{id(1), id(2)}
	// Free exactly 3 hours on Monday only, so two sessions must be back to back.
	free := freeOn(players, []int{monday}, Range{hm(18, 0), hm(21, 0)})
	song := Song{ID: id(100), EventID: eventA, Players: players, Days: mondays}

	t.Run("two rooms: second session in the other room", func(t *testing.T) {
		got := Plan(Input{Songs: []Song{song}, Rooms: []uuid.UUID{room1, room2}, Free: free, Settings: DefaultSettings()})
		require.Len(t, got, 2)
		assert.Equal(t, hm(19, 30), got[0].Time.End)
		assert.Equal(t, got[0].Time.End, got[1].Time.Start)
		assert.NotEqual(t, got[0].RoomID, got[1].RoomID)
	})
	t.Run("one room: no back-to-back session", func(t *testing.T) {
		got := Plan(Input{Songs: []Song{song}, Rooms: []uuid.UUID{room1}, Free: free, Settings: DefaultSettings()})
		assert.Len(t, got, 1)
	})
}

func TestPlanRoomsRunOut(t *testing.T) {
	evening := Range{hm(18, 0), hm(19, 30)}
	var songs []Song
	var members []uuid.UUID
	for i := range 3 {
		p := id(10 + i)
		members = append(members, p)
		songs = append(songs, Song{ID: id(100 + i), EventID: eventA, Players: []uuid.UUID{p}, Days: mondays, Important: i == 2})
	}
	got := Plan(Input{
		Songs:    songs,
		Rooms:    []uuid.UUID{room1, room2},
		Free:     freeOn(members, []int{monday}, evening),
		Settings: DefaultSettings(),
	})
	require.Len(t, got, 2, "three songs want the same 1.5 hours, but there are two rooms")
	booked := []uuid.UUID{got[0].SongID, got[1].SongID}
	assert.Contains(t, booked, songs[2].ID, "the important song gets a room")
	assert.Contains(t, booked, songs[0].ID, "then the lower song ID (equal scores)")
}

func TestPlanFirstAssignedWins(t *testing.T) {
	shared := id(1)
	free := freeOn([]uuid.UUID{shared}, []int{monday}, Range{hm(18, 0), hm(19, 30)})
	got := Plan(Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: []uuid.UUID{shared}, Days: mondays},
			{ID: id(101), EventID: eventA, Players: []uuid.UUID{shared}, Days: mondays, Important: true},
		},
		Rooms:    []uuid.UUID{room1, room2},
		Free:     free,
		Settings: DefaultSettings(),
	})
	require.Len(t, got, 1, "one member cannot be in two rooms at once")
	assert.Equal(t, id(101), got[0].SongID)
}

func TestPlanFairnessFavoursSongsBehind(t *testing.T) {
	a, b := id(1), id(2)
	free := freeOn([]uuid.UUID{a, b}, []int{monday}, Range{hm(18, 0), hm(19, 30)})
	got := Plan(Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: []uuid.UUID{a}, Days: mondays, EarlierSessions: 4},
			{ID: id(101), EventID: eventA, Players: []uuid.UUID{b}, Days: mondays, EarlierSessions: 1},
		},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: DefaultSettings(),
	})
	require.Len(t, got, 1)
	assert.Equal(t, id(101), got[0].SongID, "the song with fewer sessions in earlier weeks goes first")
}

func TestPlanFairnessIsPerEvent(t *testing.T) {
	x, y, z := id(1), id(2), id(3)
	free := freeOn([]uuid.UUID{x, y}, []int{monday}, Range{hm(18, 0), hm(19, 30)})
	// Song X is level with the rest of event A (2 of 2). Song Y is behind
	// in event B (2 of 8: +7.5), because song Z of event B had 8 sessions;
	// Z's player is not free this week. If every song were compared with
	// the club's most rehearsed song, X would be just as far behind and win
	// on the lower ID.
	got := Plan(Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: []uuid.UUID{x}, Days: mondays, EarlierSessions: 2},
			{ID: id(101), EventID: eventB, Players: []uuid.UUID{y}, Days: mondays, EarlierSessions: 2},
			{ID: id(102), EventID: eventB, Players: []uuid.UUID{z}, Days: mondays, EarlierSessions: 8},
		},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: DefaultSettings(),
	})
	require.Len(t, got, 1)
	assert.Equal(t, id(101), got[0].SongID)
}

func TestPlanPrefersTimesWhenMorePlayersAreFree(t *testing.T) {
	players := []uuid.UUID{id(1), id(2), id(3), id(4)}
	free := merge(
		freeOn(players[:3], []int{monday}, Range{hm(17, 0), hm(21, 0)}),
		freeOn(players[3:], []int{monday}, Range{hm(19, 0), hm(21, 0)}),
	)
	s := DefaultSettings()
	s.Limits = Limits{PerWeek: 1, PerDay: 1}
	got := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: players, Days: mondays}},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: s,
	})
	require.Len(t, got, 1)
	assert.Equal(t, hm(19, 0), got[0].Time.Start, "the earliest time when all four are free")
	assert.Len(t, got[0].Attendees, 4)
}

func TestPlanNothingToBook(t *testing.T) {
	players := []uuid.UUID{id(1)}
	free := freeOn(players, []int{monday}, Range{hm(18, 0), hm(20, 0)})
	song := Song{ID: id(100), EventID: eventA, Players: players, Days: mondays}

	assert.Empty(t, Plan(Input{Songs: []Song{song}, Free: free, Settings: DefaultSettings()}), "no rooms")
	assert.Empty(t, Plan(Input{Rooms: []uuid.UUID{room1}, Free: free, Settings: DefaultSettings()}), "no songs")
	noPlayers := song
	noPlayers.Players = nil
	assert.Empty(t, Plan(Input{Songs: []Song{noPlayers}, Rooms: []uuid.UUID{room1}, Free: free, Settings: DefaultSettings()}), "song without players")
}

func TestPlanCountsAPlayerListedTwiceOnce(t *testing.T) {
	a, b := id(1), id(2)
	free := freeOn([]uuid.UUID{a}, []int{monday}, Range{hm(18, 0), hm(19, 30)})
	// a is listed twice (for example in two parts); with b busy that is
	// 1 of 2 players, not 2 of 3.
	got := Plan(Input{
		Songs:    []Song{{ID: id(100), EventID: eventA, Players: []uuid.UUID{a, a, b}, Days: mondays, Important: true}},
		Rooms:    []uuid.UUID{room1},
		Free:     free,
		Settings: DefaultSettings(),
	})
	assert.Empty(t, got)
}

func TestPlanIsDeterministic(t *testing.T) {
	var songs []Song
	var members []uuid.UUID
	for i := range 8 {
		var players []uuid.UUID
		for j := range 4 {
			// Neighbouring songs share members, so bookings interact.
			players = append(players, id(1+(i*3+j)%20))
		}
		songs = append(songs, Song{ID: id(100 + i), EventID: eventA, Players: players, Days: weekdays, Important: i%3 == 0, EarlierSessions: i % 4})
	}
	for i := range 20 {
		members = append(members, id(1+i))
	}
	free := merge(
		freeOn(members[:10], []int{0, 1, 2}, Range{hm(17, 0), hm(21, 0)}),
		freeOn(members[10:], []int{1, 2, 3, 4}, Range{hm(18, 0), hm(22, 0)}),
	)
	in := Input{Songs: songs, Rooms: []uuid.UUID{room1, room2}, Free: free, Settings: DefaultSettings()}
	first := Plan(in)
	require.NotEmpty(t, first)

	again := Plan(in)
	assert.Equal(t, first, again, "same input, same schedule")

	reversed := in
	reversed.Songs = slices.Clone(songs)
	slices.Reverse(reversed.Songs)
	assert.Equal(t, briefs(first), briefs(Plan(reversed)), "the order songs are listed in does not matter")

	// Whatever the input, the rules hold.
	for i, a := range first {
		assert.Equal(t, SessionMinutes, a.Time.End-a.Time.Start)
		for _, b := range first[i+1:] {
			if a.Day != b.Day || !a.Time.overlaps(b.Time) {
				continue
			}
			assert.NotEqual(t, a.RoomID, b.RoomID, "one song per room at a time")
			for _, p := range a.Attendees {
				assert.NotContains(t, b.Attendees, p, "a member in two rooms at once")
			}
		}
	}
}

func TestLimitsValidate(t *testing.T) {
	tests := []struct {
		name string
		l    Limits
		ok   bool
	}{
		{"defaults", DefaultLimits(), true},
		{"one a week", Limits{PerWeek: 1, PerDay: 1}, true},
		{"zero a week", Limits{PerWeek: 0, PerDay: 1}, false},
		{"more a day than a week", Limits{PerWeek: 1, PerDay: 2}, false},
		{"too many a day", Limits{PerWeek: 14, PerDay: 5}, false},
		{"too many a week", Limits{PerWeek: 15, PerDay: 2}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.l.Validate()
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

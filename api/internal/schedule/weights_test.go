package schedule

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// These tests show how each weight changes a real choice between songs, so
// tuning the settings (or the defaults) has a visible, checked effect.

// one free stretch on the given days for every member listed.
func evening(members []uuid.UUID, days ...int) map[uuid.UUID][DaysPerWeek][]Range {
	return freeOn(members, days, Range{hm(18, 0), hm(19, 30)})
}

func TestMarkWeight(t *testing.T) {
	a := []uuid.UUID{id(1), id(2), id(3), id(4)}
	b := []uuid.UUID{id(5), id(6), id(7), id(8)}
	// One room, one possible session: song A (normal) has everyone, song B
	// (important) is missing one player.
	in := Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: a, Days: mondays},
			{ID: id(101), EventID: eventA, Players: b, Days: mondays, Important: true},
		},
		Rooms: []uuid.UUID{room1},
		Free:  merge(evening(a, monday), evening(b[:3], monday)),
	}
	tests := []struct {
		name string
		mark float64
		want uuid.UUID
	}{
		{"default: a full band beats the mark (110 vs 95)", 10, id(100)},
		{"mark raised to 30: the important song wins (110 vs 115)", 30, id(101)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in.Settings = DefaultSettings()
			in.Settings.Weights.Mark = tt.mark
			got := Plan(in)
			if assert.Len(t, got, 1) {
				assert.Equal(t, tt.want, got[0].SongID)
			}
		})
	}
}

func TestFairnessWeight(t *testing.T) {
	a, b := []uuid.UUID{id(1)}, []uuid.UUID{id(2)}
	// Equally free; song B had no session yet while song A had 3.
	in := Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: a, Days: mondays, EarlierSessions: 3},
			{ID: id(101), EventID: eventA, Players: b, Days: mondays},
		},
		Rooms: []uuid.UUID{room1},
		Free:  merge(evening(a, monday), evening(b, monday)),
	}
	tests := []struct {
		name     string
		fairness float64
		want     uuid.UUID
	}{
		{"default: the song behind goes first", 10, id(101)},
		{"fairness off: equal scores, the lower song ID", 0, id(100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in.Settings = DefaultSettings()
			in.Settings.Weights.Fairness = tt.fairness
			got := Plan(in)
			if assert.Len(t, got, 1) {
				assert.Equal(t, tt.want, got[0].SongID)
			}
		})
	}
}

func TestPracticedWeight(t *testing.T) {
	a, b := []uuid.UUID{id(1)}, []uuid.UUID{id(2)}
	// One room, one session a day on Monday and Tuesday; song A is
	// important, so it takes Monday either way.
	in := Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: a, Days: weekdays, Important: true},
			{ID: id(101), EventID: eventA, Players: b, Days: weekdays},
		},
		Rooms: []uuid.UUID{room1},
		Free:  merge(evening(a, 0, 1), evening(b, 0, 1)),
	}
	tests := []struct {
		name      string
		practiced float64
		tuesday   uuid.UUID
	}{
		{"default: A already rehearsed, so B gets Tuesday (110 vs 100)", 20, id(101)},
		{"penalty off: A takes Tuesday too and B gets nothing (120 vs 110)", 0, id(100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in.Settings = DefaultSettings()
			in.Settings.Weights.Practiced = tt.practiced
			got := Plan(in)
			if assert.Len(t, got, 2) {
				assert.Equal(t, id(100), got[0].SongID, "Monday")
				assert.Equal(t, tt.tuesday, got[1].SongID, "Tuesday")
			}
		})
	}
}

func TestAvailabilityWeightAgainstBonuses(t *testing.T) {
	a := []uuid.UUID{id(1), id(2), id(3), id(4)}
	b := []uuid.UUID{id(5), id(6), id(7), id(8)}
	// As in TestMarkWeight, with B also behind: with availability weighted
	// low, the bonuses decide (A 25 vs B 18.75+10+10).
	in := Input{
		Songs: []Song{
			{ID: id(100), EventID: eventA, Players: a, Days: mondays, EarlierSessions: 2},
			{ID: id(101), EventID: eventA, Players: b, Days: mondays, Important: true},
		},
		Rooms:    []uuid.UUID{room1},
		Free:     merge(evening(a, monday), evening(b[:3], monday)),
		Settings: DefaultSettings(),
	}
	got := Plan(in)
	if assert.Len(t, got, 1) {
		assert.Equal(t, id(100), got[0].SongID, "default: the full band (100 vs 95)")
	}

	in.Settings.Weights.Availability = 25
	got = Plan(in)
	if assert.Len(t, got, 1) {
		assert.Equal(t, id(101), got[0].SongID, "availability weighted low: the bonuses win (25 vs 38.75)")
	}
}

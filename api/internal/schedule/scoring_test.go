package schedule

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRatio(t *testing.T) {
	tests := []struct {
		name string
		f    Factors
		want float64
	}{
		{"everyone free", Factors{Players: 4, Free: 4}, 1},
		{"three of four", Factors{Players: 4, Free: 3}, 0.75},
		{"nobody free", Factors{Players: 4, Free: 0}, 0},
		{"song without players", Factors{Players: 0, Free: 0}, 0},
		{"free never counts above players", Factors{Players: 2, Free: 3}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.InDelta(t, tt.want, tt.f.Ratio(), 1e-9)
		})
	}
}

func TestBehind(t *testing.T) {
	tests := []struct {
		name string
		f    Factors
		want float64
	}{
		{"no song rehearsed yet", Factors{EventSessions: 0, EventMostSessions: 0}, 1},
		{"no sessions while another song had some", Factors{EventSessions: 0, EventMostSessions: 4}, 1},
		{"half as many as the most", Factors{EventSessions: 2, EventMostSessions: 4}, 0.5},
		{"the most rehearsed song", Factors{EventSessions: 4, EventMostSessions: 4}, 0},
		{"more than the most never goes negative", Factors{EventSessions: 5, EventMostSessions: 4}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.InDelta(t, tt.want, tt.f.Behind(), 1e-9)
		})
	}
}

func TestScore(t *testing.T) {
	w := DefaultWeights()
	// Every song of the event already had 2 sessions in earlier weeks, so
	// the fairness bonus is 0 unless a case changes it.
	base := Factors{Players: 4, Free: 4, EventSessions: 2, EventMostSessions: 2}

	tests := []struct {
		name   string
		change func(f *Factors)
		want   float64
	}{
		{"whole band free", func(f *Factors) {}, 100},
		{"one player missing", func(f *Factors) { f.Free = 3 }, 75},
		{"important song", func(f *Factors) { f.Important = true }, 110},
		{"no sessions yet while others had 2", func(f *Factors) { f.EventSessions = 0 }, 110},
		{"half as many sessions as the most", func(f *Factors) { f.EventSessions = 1 }, 105},
		{"already one session this week", func(f *Factors) { f.WeekSessions = 1 }, 80},
		{"already two sessions this week", func(f *Factors) { f.WeekSessions = 2 }, 60},
		{"song without players", func(f *Factors) { f.Players, f.Free = 0, 0 }, 0},
		{
			"all factors together",
			func(f *Factors) { f.Free, f.Important, f.EventSessions, f.WeekSessions = 3, true, 1, 1 },
			75 + 10 + 5 - 20,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := base
			tt.change(&f)
			assert.InDelta(t, tt.want, w.Score(f), 1e-9)
		})
	}
}

// The default weights are meant to keep availability first: these checks
// fail if someone changes the defaults so that a bonus beats a fuller band.
func TestDefaultWeightsKeepAvailabilityFirst(t *testing.T) {
	w := DefaultWeights()

	full := Factors{Players: 4, Free: 4, EventSessions: 2, EventMostSessions: 2}
	missingOne := Factors{Players: 4, Free: 3, Important: true, EventSessions: 0, EventMostSessions: 2}
	assert.Greater(t, w.Score(full), w.Score(missingOne),
		"a whole band should beat an important, behind song with one of four missing")

	secondSession := Factors{Players: 4, Free: 4, WeekSessions: 1}
	firstSession := Factors{Players: 4, Free: 3}
	assert.Greater(t, w.Score(secondSession), w.Score(firstSession),
		"a second session with everyone should still beat a first session with one of four missing")
}

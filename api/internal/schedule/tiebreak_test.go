package schedule

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// cand is a candidate of song id(n) with the given number of players.
func cand(n, players, day, start int) *candidate {
	s := &songState{Song: Song{ID: id(n), Players: make([]uuid.UUID, players)}}
	return &candidate{song: s, day: day, time: Range{start, start + SessionMinutes}}
}

func eval(score float64, free int) evaluation {
	return evaluation{score: score, attendees: make([]uuid.UUID, free)}
}

func TestBetter(t *testing.T) {
	type side struct {
		ev evaluation
		c  *candidate
	}
	tests := []struct {
		name string
		a, b side
		want bool // a is chosen over b
	}{
		{
			"higher score wins, even with fewer players free",
			side{eval(110, 3), cand(1, 4, 0, hm(18, 0))}, side{eval(100, 4), cand(2, 4, 0, hm(18, 0))}, true,
		},
		{
			"scores equal up to rounding: the larger share of the band wins",
			side{eval(100, 3), cand(1, 3, 0, hm(18, 0))}, side{eval(100+1e-12, 3), cand(2, 4, 0, hm(18, 0))}, true,
		},
		{
			"2 of 3 loses to 3 of 4",
			side{eval(100, 2), cand(1, 3, 0, hm(18, 0))}, side{eval(100, 3), cand(2, 4, 0, hm(18, 0))}, false,
		},
		{
			"same share (3 of 4, 6 of 8): the earlier day wins",
			side{eval(100, 6), cand(2, 8, 1, hm(18, 0))}, side{eval(100, 3), cand(1, 4, 2, hm(17, 0))}, true,
		},
		{
			"same day: the earlier start wins",
			side{eval(100, 4), cand(2, 4, 1, hm(17, 30))}, side{eval(100, 4), cand(1, 4, 1, hm(18, 0))}, true,
		},
		{
			"everything equal: the lower song ID wins",
			side{eval(100, 4), cand(1, 4, 1, hm(18, 0))}, side{eval(100, 4), cand(2, 4, 1, hm(18, 0))}, true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, better(tt.a.ev, tt.a.c, tt.b.ev, tt.b.c))
			assert.Equal(t, !tt.want, better(tt.b.ev, tt.b.c, tt.a.ev, tt.a.c), "the order is the same seen from the other side")
		})
	}
}

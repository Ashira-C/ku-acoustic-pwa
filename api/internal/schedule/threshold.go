package schedule

import "math"

// Thresholds decide whether enough of a band can come for a session to be
// worth booking at all; Score only orders the sessions that pass. A song
// marked important gets a lower threshold, so it can still rehearse in a
// week when its players are hard to bring together.
type Thresholds struct {
	// Normal is the share of a song's players who must be free.
	Normal float64 `json:"normal"`
	// Important is the share for a song marked important; never above Normal.
	Important float64 `json:"important"`
}

// DefaultThresholds: three of four players for a normal song, three of five
// for an important one. Both are above one half, so a session always has
// most of the band ("คนส่วนมากในเพลง", Phase 4).
func DefaultThresholds() Thresholds {
	return Thresholds{Normal: 0.75, Important: 0.6}
}

// Validate checks values the ADMIN may set: each share must be above one
// half and at most 1, and an important song's share may not be higher than
// a normal song's.
func (t Thresholds) Validate() error {
	for _, v := range []struct {
		field string
		share float64
	}{{"thresholds.normal", t.Normal}, {"thresholds.important", t.Important}} {
		if math.IsNaN(v.share) || v.share <= 0.5 || v.share > 1 {
			return invalid(v.field, "must be above 0.5 and at most 1")
		}
	}
	if t.Important > t.Normal {
		return invalid("thresholds.important", "must not be above the normal threshold")
	}
	return nil
}

// For is the share that applies to a song.
func (t Thresholds) For(important bool) float64 {
	if important {
		return t.Important
	}
	return t.Normal
}

// MinFree is how many of a song's players must be free: the share rounded
// up, and never less than one. Counting people avoids comparing fractions:
// 2/3 is not exactly 0.6667 as a float, but "2 of 3 players" is exact.
// A song without players gets 1, which no session can reach.
func (t Thresholds) MinFree(players int, important bool) int {
	if players <= 0 {
		return 1
	}
	// The small tolerance keeps 0.75 x 4 at 3 even if the multiplication
	// lands a hair above 3.
	n := int(math.Ceil(t.For(important)*float64(players) - 1e-9))
	return max(n, 1)
}

// Enough reports whether a candidate session has enough players free.
func (t Thresholds) Enough(f Factors) bool {
	return f.Players > 0 && f.Free >= t.MinFree(f.Players, f.Important)
}

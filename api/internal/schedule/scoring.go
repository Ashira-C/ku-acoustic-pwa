// Package schedule builds the weekly rehearsal schedule (Phase 5, greedy v1).
//
// The scheduler looks at every candidate session: one song, one day, one
// 1.5-hour stretch starting on the hour or half hour. Each candidate gets a
// score, the best one is booked, the candidates it affects are scored again,
// and this repeats until nothing can be booked. This file holds the score.
package schedule

// Weights tune how candidate sessions are ranked. The ADMIN will be able to
// change them; DefaultWeights are the values used until then.
type Weights struct {
	// Availability is the score of a session where every player is free;
	// a session where only part of the band is free gets that share of it.
	Availability float64
	// Mark is added for a song the management team marked as important.
	Mark float64
	// Fairness is the most a song can get for having had fewer sessions
	// than the other songs of its event in earlier weeks.
	Fairness float64
	// Practiced is taken off for every session the song already has this
	// week, so one song does not take all the good times.
	Practiced float64
}

// DefaultWeights keep availability the main factor: a whole band being free
// (100) matters more than the bonuses, and one missing player out of four
// (-25) outweighs the important mark (10) and being behind (at most 10)
// together. A second session in the same week costs 20, so a song is booked
// again only when it is clearly the best use of a room.
func DefaultWeights() Weights {
	return Weights{Availability: 100, Mark: 10, Fairness: 10, Practiced: 20}
}

// Factors describe one candidate session at the moment it is scored. The
// counts change while the week is being built, which is why candidates are
// scored again after every booking.
type Factors struct {
	// Players is the number of active players in the song.
	Players int
	// Free is how many of them are free for the whole 1.5 hours and not
	// already booked for another song at that time.
	Free int
	// Important is the song's importance mark.
	Important bool
	// EventSessions is how many sessions the song had in earlier weeks.
	EventSessions int
	// EventMostSessions is the most sessions any song of the same event had
	// in earlier weeks.
	EventMostSessions int
	// WeekSessions is how many sessions the song already has this week.
	WeekSessions int
}

// Ratio is the share of the song's players who can come (0 to 1).
func (f Factors) Ratio() float64 {
	if f.Players <= 0 {
		return 0
	}
	return float64(min(f.Free, f.Players)) / float64(f.Players)
}

// Behind is how far the song is behind the event's most rehearsed song in
// earlier weeks, from 0 (rehearsed as much as any song) to 1 (no sessions
// yet while another song had some). Before any song has rehearsed, every
// song counts as fully behind, so the bonus is the same for all of them.
func (f Factors) Behind() float64 {
	if f.EventMostSessions <= 0 {
		return 1
	}
	gap := f.EventMostSessions - f.EventSessions
	if gap <= 0 {
		return 0
	}
	return float64(gap) / float64(f.EventMostSessions)
}

// Score ranks a candidate session; higher is better. Whether a session may
// be booked at all (enough players free, room free, limits per week) is
// decided elsewhere: Score only orders the sessions that may be booked.
func (w Weights) Score(f Factors) float64 {
	s := w.Availability * f.Ratio()
	if f.Important {
		s += w.Mark
	}
	s += w.Fairness * f.Behind()
	s -= w.Practiced * float64(f.WeekSessions)
	return s
}

package schedule

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/google/uuid"
)

const (
	// SessionMinutes: a rehearsal session is always exactly 1.5 hours
	// (Phase 4, Peak).
	SessionMinutes = 90
	// Sessions start on the hour or half hour, like free time is entered.
	startStep = 30
	// Free time lies between 06:00 and 24:00, so sessions do too.
	firstStart = 6 * 60
	dayEnd     = 24 * 60
	// DaysPerWeek: days are numbered 0 (Monday) to 6 (Sunday).
	DaysPerWeek = 7
)

// Range is a stretch of one day in minutes after midnight; End is after Start.
type Range struct {
	Start int
	End   int
}

func (r Range) overlaps(o Range) bool { return r.Start < o.End && o.Start < r.End }

func (r Range) covers(o Range) bool { return r.Start <= o.Start && o.End <= r.End }

// Song is one song to rehearse this week, as the scheduler needs it.
type Song struct {
	ID        uuid.UUID
	EventID   uuid.UUID
	Important bool
	// Players are the song's active players. Inactive members who are still
	// listed in the song are left out by the caller.
	Players []uuid.UUID
	// Days marks the days of this week the song's event may rehearse on
	// (inside its rehearsal dates, not on the dress rehearsal or the
	// performance, weekends only when the event allows them).
	Days [DaysPerWeek]bool
	// EarlierSessions is how many sessions the song had in earlier weeks.
	EarlierSessions int
}

// Input is everything one week's schedule is built from.
type Input struct {
	Songs []Song
	// Rooms are the active rooms, in the order to try them.
	Rooms []uuid.UUID
	// Free is each member's free time per day of the week. Ranges of a day
	// are sorted and merged (as availability stores them); a member or day
	// that is missing is not free.
	Free     map[uuid.UUID][DaysPerWeek][]Range
	Settings Settings
}

// Session is one booked rehearsal.
type Session struct {
	SongID  uuid.UUID
	EventID uuid.UUID
	RoomID  uuid.UUID
	Day     int
	Time    Range
	// Attendees are the players booked for this session (free, and not
	// booked for another song at the same time); Absent are the song's
	// other active players, who cannot come. Players is how many active
	// players the song has (len(Attendees) + len(Absent)).
	Attendees []uuid.UUID
	Absent    []uuid.UUID
	Players   int
	Score     float64
}

// candidate is one session that could still be booked.
type candidate struct {
	song *songState
	day  int
	time Range
	// free are the players whose free time covers the whole session. Who of
	// them is still unbooked is worked out each round.
	free []uuid.UUID
}

type songState struct {
	Song
	eventMost int // most EarlierSessions of any song of the same event
	week      int // sessions booked this week
	perDay    [DaysPerWeek]int
	booked    []*Session
}

// planner holds the week while it is being built.
type planner struct {
	settings Settings
	rooms    []uuid.UUID
	// busy: when each member is already booked, per day.
	busy map[uuid.UUID]*[DaysPerWeek][]Range
	// roomUse: the sessions booked in each room, per day.
	roomUse map[uuid.UUID]*[DaysPerWeek][]Range
}

// Plan builds one week's schedule greedily: of all sessions that may be
// booked, book the one with the best score, update who is busy and how much
// each song has, and repeat until nothing more can be booked. The result
// depends only on the input, so running it again gives the same schedule.
// Sessions come back sorted by day, then start time, then room order.
func Plan(in Input) []Session {
	if len(in.Rooms) == 0 {
		return []Session{}
	}
	p := &planner{
		settings: in.Settings,
		rooms:    in.Rooms,
		busy:     map[uuid.UUID]*[DaysPerWeek][]Range{},
		roomUse:  map[uuid.UUID]*[DaysPerWeek][]Range{},
	}
	for _, r := range in.Rooms {
		p.roomUse[r] = &[DaysPerWeek][]Range{}
	}

	cands := p.candidates(newSongStates(in.Songs), in.Free)
	var sessions []*Session
	for {
		var best *candidate
		var bestEval evaluation
		alive := cands[:0]
		for _, c := range cands {
			ev, ok := p.evaluate(c)
			if !ok {
				continue // can never be booked again: drop it for good
			}
			alive = append(alive, c)
			if best == nil || better(ev, c, bestEval, best) {
				best, bestEval = c, ev
			}
		}
		cands = alive
		if best == nil {
			break
		}
		sessions = append(sessions, p.book(best, bestEval))
	}

	out := make([]Session, len(sessions))
	for i, s := range sessions {
		out[i] = *s
	}
	roomOrder := map[uuid.UUID]int{}
	for i, r := range in.Rooms {
		roomOrder[r] = i
	}
	slices.SortFunc(out, func(a, b Session) int {
		return cmp.Or(
			cmp.Compare(a.Day, b.Day),
			cmp.Compare(a.Time.Start, b.Time.Start),
			cmp.Compare(roomOrder[a.RoomID], roomOrder[b.RoomID]),
		)
	})
	return out
}

func newSongStates(songs []Song) []*songState {
	most := map[uuid.UUID]int{}
	for _, s := range songs {
		most[s.EventID] = max(most[s.EventID], s.EarlierSessions)
	}
	out := make([]*songState, 0, len(songs))
	for _, s := range songs {
		s.Players = uniquePlayers(s.Players)
		if len(s.Players) == 0 {
			continue // nobody to rehearse
		}
		out = append(out, &songState{Song: s, eventMost: most[s.EventID]})
	}
	return out
}

func uniquePlayers(ids []uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// candidates lists every session that could be booked before anything is:
// each song, each allowed day, each start time, keeping only those where
// enough players are free. Booking only ever makes players busier, so a
// session that fails now can never pass later.
func (p *planner) candidates(songs []*songState, free map[uuid.UUID][DaysPerWeek][]Range) []*candidate {
	var out []*candidate
	for _, s := range songs {
		need := p.settings.Thresholds.MinFree(len(s.Players), s.Important)
		for day := range DaysPerWeek {
			if !s.Days[day] {
				continue
			}
			for start := firstStart; start+SessionMinutes <= dayEnd; start += startStep {
				t := Range{Start: start, End: start + SessionMinutes}
				var who []uuid.UUID
				for _, id := range s.Players {
					if isFreeFor(free[id][day], t) {
						who = append(who, id)
					}
				}
				if len(who) >= need {
					out = append(out, &candidate{song: s, day: day, time: t, free: who})
				}
			}
		}
	}
	return out
}

func isFreeFor(ranges []Range, t Range) bool {
	for _, r := range ranges {
		if r.covers(t) {
			return true
		}
	}
	return false
}

// evaluation is a bookable candidate's state in one round.
type evaluation struct {
	attendees []uuid.UUID
	room      uuid.UUID
	score     float64
}

// evaluate scores a candidate for this round, or reports false when it
// cannot be booked. Every reason only gets worse as the week fills up (the
// song reached a limit, it would clash with a session of its own song, too
// few players are left unbooked, no room is left), so a candidate that
// fails once is dropped for good and later rounds get faster.
func (p *planner) evaluate(c *candidate) (evaluation, bool) {
	s := c.song
	lim := p.settings.Limits
	if s.week >= lim.PerWeek || s.perDay[c.day] >= lim.PerDay {
		return evaluation{}, false
	}
	for _, b := range s.booked {
		if b.Day == c.day && b.Time.overlaps(c.time) {
			return evaluation{}, false // a song rehearses in one room at a time
		}
	}

	attendees := make([]uuid.UUID, 0, len(c.free))
	for _, id := range c.free {
		if !p.isBusy(id, c.day, c.time) {
			attendees = append(attendees, id)
		}
	}
	f := Factors{
		Players:           len(s.Players),
		Free:              len(attendees),
		Important:         s.Important,
		EventSessions:     s.EarlierSessions,
		EventMostSessions: s.eventMost,
		WeekSessions:      s.week,
	}
	if !p.settings.Thresholds.Enough(f) {
		return evaluation{}, false
	}
	room, found := p.pickRoom(c)
	if !found {
		return evaluation{}, false
	}
	return evaluation{attendees: attendees, room: room, score: p.settings.Weights.Score(f)}, true
}

func (p *planner) isBusy(id uuid.UUID, day int, t Range) bool {
	b := p.busy[id]
	if b == nil {
		return false
	}
	for _, r := range b[day] {
		if r.overlaps(t) {
			return true
		}
	}
	return false
}

// pickRoom finds the first room (in input order) that is free for the whole
// session. A session that runs straight on from, or straight into, another
// session of the same song must be in a different room (Peak: the same
// song may not stay in one room for more than 1.5 hours).
func (p *planner) pickRoom(c *candidate) (uuid.UUID, bool) {
	var avoid []uuid.UUID
	for _, b := range c.song.booked {
		if b.Day == c.day && (b.Time.End == c.time.Start || c.time.End == b.Time.Start) {
			avoid = append(avoid, b.RoomID)
		}
	}
	for _, r := range p.rooms {
		if slices.Contains(avoid, r) {
			continue
		}
		taken := false
		for _, used := range p.roomUse[r][c.day] {
			if used.overlaps(c.time) {
				taken = true
				break
			}
		}
		if !taken {
			return r, true
		}
	}
	return uuid.UUID{}, false
}

// better orders two bookable candidates: higher score, then more of the
// band free (compared as whole numbers), then earlier day, earlier start,
// and finally the song ID, so equal choices always resolve the same way.
func better(a evaluation, ac *candidate, b evaluation, bc *candidate) bool {
	const eps = 1e-9
	if a.score > b.score+eps {
		return true
	}
	if b.score > a.score+eps {
		return false
	}
	// a.free/a.players > b.free/b.players without dividing.
	ra := len(a.attendees) * len(bc.song.Players)
	rb := len(b.attendees) * len(ac.song.Players)
	if ra != rb {
		return ra > rb
	}
	if ac.day != bc.day {
		return ac.day < bc.day
	}
	if ac.time.Start != bc.time.Start {
		return ac.time.Start < bc.time.Start
	}
	return bytes.Compare(ac.song.ID[:], bc.song.ID[:]) < 0
}

// book records a session: its players and room are taken for that time and
// the song's counts go up, which changes the next round's scores.
func (p *planner) book(c *candidate, ev evaluation) *Session {
	absent := []uuid.UUID{}
	for _, id := range c.song.Players {
		if !slices.Contains(ev.attendees, id) {
			absent = append(absent, id)
		}
	}
	s := &Session{
		SongID:    c.song.ID,
		EventID:   c.song.EventID,
		RoomID:    ev.room,
		Day:       c.day,
		Time:      c.time,
		Attendees: ev.attendees,
		Absent:    absent,
		Players:   len(c.song.Players),
		Score:     ev.score,
	}
	for _, id := range ev.attendees {
		b := p.busy[id]
		if b == nil {
			b = &[DaysPerWeek][]Range{}
			p.busy[id] = b
		}
		b[c.day] = append(b[c.day], c.time)
	}
	p.roomUse[ev.room][c.day] = append(p.roomUse[ev.room][c.day], c.time)
	c.song.week++
	c.song.perDay[c.day]++
	c.song.booked = append(c.song.booked, s)
	return s
}

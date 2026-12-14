// Package availability is members' free time for rehearsals.
//
// Rules (decided 2026-12-15):
//   - each member keeps one set of free time, shared by every event; free
//     time is entered per day (it differs day to day) as ranges on :00/:30
//   - a day without ranges means "not free"
//   - a member saves one week (Monday to Sunday) at a time; the week is
//     locked at Monday 06:00 Bangkok, when the weekly schedule is made
//   - members who play in an announced song of an active event must fill in
//     the days of that event's rehearsal dates (weekends only for events that
//     allow weekend rehearsals); any active member may fill in any week
//   - the management team sees, per song, when each player is free
package availability

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

var (
	// ErrWeekLocked: the week's schedule has been made from this free time.
	ErrWeekLocked = errors.New("availability: week is locked")
	// ErrMemberInactive: INACTIVE and ALUMNI members do not rehearse.
	ErrMemberInactive = errors.New("availability: member is not active")
	ErrSongNotFound   = errors.New("availability: song not found")
)

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	// RehearsalEvents: events the member must fill in free time for that
	// end on or after from.
	RehearsalEvents(ctx context.Context, userID uuid.UUID, from event.Date) ([]EventWindow, error)
	Ranges(ctx context.Context, userIDs []uuid.UUID, from, to event.Date) ([]RangeRow, error)
	// Submissions: when each member last saved the week (missing: never).
	Submissions(ctx context.Context, userIDs []uuid.UUID, weekStart event.Date) (map[uuid.UUID]time.Time, error)
	Song(ctx context.Context, songID uuid.UUID) (SongInfo, error) // ErrSongNotFound if none
	SongPlayers(ctx context.Context, songID uuid.UUID) ([]Player, error)
	// InTx runs fn in one database transaction: every write in fn is kept,
	// or none is (fn returned an error).
	InTx(ctx context.Context, fn func(tx txStore) error) error
}

type txStore interface {
	// MemberActive share-locks the member (auth.ErrForbidden if the account
	// no longer exists).
	MemberActive(ctx context.Context, userID uuid.UUID) (bool, error)
	// MarkSubmitted records the save and locks the week row until the
	// transaction ends, so two saves of the same week take turns.
	MarkSubmitted(ctx context.Context, userID uuid.UUID, weekStart event.Date) (time.Time, error)
	// ReplaceRanges makes days the member's free time from..to.
	ReplaceRanges(ctx context.Context, userID uuid.UUID, from, to event.Date, days map[event.Date][]Range) error
}

type Service struct {
	store  store
	now    func() time.Time
	logger *slog.Logger
}

func NewService(s store, logger *slog.Logger) *Service {
	return &Service{store: s, now: time.Now, logger: logger}
}

// MyWeek returns the caller's free time for the week containing rawWeek
// (empty: this week).
func (s *Service) MyWeek(ctx context.Context, actor auth.Principal, rawWeek string) (Week, error) {
	now := s.now()
	weekStart, err := parseWeek(rawWeek, now)
	if err != nil {
		return Week{}, err
	}
	return s.week(ctx, actor.UserID, weekStart, now)
}

func (s *Service) week(ctx context.Context, userID uuid.UUID, weekStart event.Date, now time.Time) (Week, error) {
	weekEnd := addDays(weekStart, 6)
	today := event.DateIn(now, event.Bangkok)

	windows, err := s.store.RehearsalEvents(ctx, userID, today)
	if err != nil {
		return Week{}, err
	}
	rows, err := s.store.Ranges(ctx, []uuid.UUID{userID}, weekStart, weekEnd)
	if err != nil {
		return Week{}, err
	}
	subs, err := s.store.Submissions(ctx, []uuid.UUID{userID}, weekStart)
	if err != nil {
		return Week{}, err
	}

	w := Week{
		WeekStart: weekStart,
		Locked:    !now.Before(lockedAt(weekStart)),
		Days:      make([]Day, 7),
		Events:    windows,
	}
	if w.Events == nil {
		w.Events = []EventWindow{}
	}
	if at, ok := subs[userID]; ok {
		t := at.In(event.Bangkok)
		w.SubmittedAt = &t
	}
	byDate := groupByDate(rows)
	for i := range w.Days {
		d := addDays(weekStart, i)
		required := false
		for _, win := range windows {
			if win.covers(d) {
				required = true
				break
			}
		}
		w.Days[i] = Day{Date: d, Required: required, Ranges: orEmpty(byDate[d])}
	}
	return w, nil
}

// SaveMyWeek replaces the caller's free time for one week. Days not sent
// have no free time. Sending the same week again gives the same result.
func (s *Service) SaveMyWeek(ctx context.Context, actor auth.Principal, rawWeek string, in []DayInput) (Week, error) {
	now := s.now()
	weekStart, err := parseWeek(rawWeek, now)
	if err != nil {
		return Week{}, err
	}
	if !now.Before(lockedAt(weekStart)) {
		return Week{}, ErrWeekLocked
	}
	if weekStart.After(addDays(mondayOf(event.DateIn(now, event.Bangkok)), 7*maxWeeksAhead)) {
		return Week{}, invalid("week", "can be at most %d weeks ahead", maxWeeksAhead)
	}
	days, err := parseDays(weekStart, in)
	if err != nil {
		return Week{}, err
	}

	err = s.store.InTx(ctx, func(tx txStore) error {
		active, err := tx.MemberActive(ctx, actor.UserID)
		if err != nil {
			return err
		}
		if !active {
			return ErrMemberInactive // the token is up to 15 minutes old
		}
		if _, err := tx.MarkSubmitted(ctx, actor.UserID, weekStart); err != nil {
			return err
		}
		return tx.ReplaceRanges(ctx, actor.UserID, weekStart, addDays(weekStart, 6), days)
	})
	if err != nil {
		return Week{}, err
	}
	s.logger.InfoContext(ctx, "availability saved",
		slog.String("user_id", actor.UserID.String()),
		slog.String("week_start", weekStart.String()),
	)
	return s.week(ctx, actor.UserID, weekStart, now)
}

// SongWeek shows the management team when each player of a song is free
// during one week, and who has not sent that week yet.
func (s *Service) SongWeek(ctx context.Context, actor auth.Principal, songID uuid.UUID, rawWeek string) (SongWeek, error) {
	if !actor.Role.AtLeast(auth.RoleManager) {
		return SongWeek{}, auth.ErrForbidden
	}
	weekStart, err := parseWeek(rawWeek, s.now())
	if err != nil {
		return SongWeek{}, err
	}
	weekEnd := addDays(weekStart, 6)

	song, err := s.store.Song(ctx, songID)
	if err != nil {
		return SongWeek{}, err
	}
	players, err := s.store.SongPlayers(ctx, songID)
	if err != nil {
		return SongWeek{}, err
	}
	ids := make([]uuid.UUID, len(players))
	for i, p := range players {
		ids[i] = p.UserID
	}
	out := SongWeek{SongID: song.ID, EventID: song.EventID, Title: song.Title, WeekStart: weekStart, Players: []PlayerWeek{}}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.store.Ranges(ctx, ids, weekStart, weekEnd)
	if err != nil {
		return SongWeek{}, err
	}
	subs, err := s.store.Submissions(ctx, ids, weekStart)
	if err != nil {
		return SongWeek{}, err
	}

	byUser := make(map[uuid.UUID][]RangeRow)
	for _, r := range rows {
		byUser[r.UserID] = append(byUser[r.UserID], r)
	}
	for _, p := range players {
		pw := PlayerWeek{Player: p, Days: make([]DayRanges, 7)}
		if at, ok := subs[p.UserID]; ok {
			t := at.In(event.Bangkok)
			pw.SubmittedAt = &t
		}
		byDate := groupByDate(byUser[p.UserID])
		for i := range pw.Days {
			d := addDays(weekStart, i)
			pw.Days[i] = DayRanges{Date: d, Ranges: orEmpty(byDate[d])}
		}
		out.Players = append(out.Players, pw)
	}
	return out, nil
}

func groupByDate(rows []RangeRow) map[event.Date][]Range {
	out := make(map[event.Date][]Range)
	for _, r := range rows {
		out[r.Date] = append(out[r.Date], r.Range)
	}
	return out
}

// orEmpty: "ranges": [] in JSON, never null.
func orEmpty(rs []Range) []Range {
	if rs == nil {
		return []Range{}
	}
	return rs
}

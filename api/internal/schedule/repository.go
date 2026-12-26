package schedule

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

// LoadSettings returns the saved settings; found is false when the ADMIN
// has never saved any (or reset them), and the defaults apply.
func (r *Repository) LoadSettings(ctx context.Context) (s Settings, updatedAt time.Time, found bool, err error) {
	row, err := r.q.GetScheduleSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{}, time.Time{}, false, nil
	}
	if err != nil {
		return Settings{}, time.Time{}, false, fmt.Errorf("get schedule settings: %w", err)
	}
	return toSettings(row), row.UpdatedAt, true, nil
}

// SaveSettings stores the settings, replacing any saved before. Values are
// already checked, so they fit the smallint columns.
func (r *Repository) SaveSettings(ctx context.Context, s Settings) (time.Time, error) {
	row, err := r.q.SaveScheduleSettings(ctx, db.SaveScheduleSettingsParams{
		WeightAvailability: s.Weights.Availability,
		WeightMark:         s.Weights.Mark,
		WeightFairness:     s.Weights.Fairness,
		WeightPracticed:    s.Weights.Practiced,
		ThresholdNormal:    s.Thresholds.Normal,
		ThresholdImportant: s.Thresholds.Important,
		SessionsPerWeek:    int16(s.Limits.PerWeek),
		SessionsPerDay:     int16(s.Limits.PerDay),
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("save schedule settings: %w", err)
	}
	return row.UpdatedAt, nil
}

// DeleteSettings removes the saved settings, so the defaults apply again.
func (r *Repository) DeleteSettings(ctx context.Context) error {
	if err := r.q.DeleteScheduleSettings(ctx); err != nil {
		return fmt.Errorf("delete schedule settings: %w", err)
	}
	return nil
}

func toSettings(row db.ScheduleSetting) Settings {
	return Settings{
		Weights: Weights{
			Availability: row.WeightAvailability,
			Mark:         row.WeightMark,
			Fairness:     row.WeightFairness,
			Practiced:    row.WeightPracticed,
		},
		Thresholds: Thresholds{Normal: row.ThresholdNormal, Important: row.ThresholdImportant},
		Limits:     Limits{PerWeek: int(row.SessionsPerWeek), PerDay: int(row.SessionsPerDay)},
	}
}

func (r *Repository) MadeWeek(ctx context.Context, weekStart event.Date) (WeekSummary, bool, error) {
	row, err := r.q.GetScheduleWeekSummary(ctx, weekStart.Time())
	if errors.Is(err, pgx.ErrNoRows) {
		return WeekSummary{}, false, nil
	}
	if err != nil {
		return WeekSummary{}, false, fmt.Errorf("get schedule week: %w", err)
	}
	return toSummary(row), true, nil
}

func (r *Repository) WeekIssues(ctx context.Context, weekStart event.Date) ([]IssueView, error) {
	rows, err := r.q.ListScheduleIssues(ctx, weekStart.Time())
	if err != nil {
		return nil, fmt.Errorf("list schedule issues: %w", err)
	}
	out := make([]IssueView, 0, len(rows))
	for _, row := range rows {
		out = append(out, IssueView{
			Kind:       IssueKind(row.Kind),
			SongID:     row.SongID,
			SongTitle:  row.SongTitle,
			EventID:    row.EventID,
			EventTitle: row.EventTitle,
		})
	}
	return out, nil
}

func (r *Repository) EventSessions(ctx context.Context, eventID uuid.UUID, weekStart event.Date) ([]SessionView, error) {
	arg := db.ListEventSessionsParams{EventID: eventID, WeekStart: weekStart.Time()}
	rows, err := r.q.ListEventSessions(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("list event sessions: %w", err)
	}
	people, err := r.q.ListEventSessionPlayers(ctx, db.ListEventSessionPlayersParams(arg))
	if err != nil {
		return nil, fmt.Errorf("list session players: %w", err)
	}
	attendees, absent := map[uuid.UUID][]Person{}, map[uuid.UUID][]Person{}
	for _, p := range people {
		person := Person{UserID: p.UserID, Nickname: p.Nickname, Name: p.Name, Status: string(p.Status)}
		if p.Attending {
			attendees[p.SessionID] = append(attendees[p.SessionID], person)
		} else {
			absent[p.SessionID] = append(absent[p.SessionID], person)
		}
	}
	out := make([]SessionView, 0, len(rows))
	for _, row := range rows {
		a, ab := attendees[row.ID], absent[row.ID]
		if a == nil {
			a = []Person{}
		}
		if ab == nil {
			ab = []Person{}
		}
		out = append(out, SessionView{
			ID:        row.ID,
			Date:      event.DateFromDB(row.Date),
			Start:     ClockTime(row.StartMinute),
			End:       ClockTime(row.EndMinute),
			Room:      RoomRef{ID: row.RoomID, Name: row.RoomName},
			Song:      SongRef{ID: row.SongID, Title: row.SongTitle, Important: row.SongImportant},
			Players:   int(row.Players),
			Attendees: a,
			Absent:    ab,
		})
	}
	return out, nil
}

func (r *Repository) InTx(ctx context.Context, fn func(tx txStore) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after Commit is a no-op, so this is safe on every path.
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := fn(txRepository{q: r.q.WithTx(tx)}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// txRepository is the txStore handed to InTx callbacks.
type txRepository struct {
	q *db.Queries
}

func (t txRepository) ClaimWeek(ctx context.Context, weekStart event.Date) (bool, error) {
	n, err := t.q.ClaimScheduleWeek(ctx, weekStart.Time())
	if err != nil {
		return false, fmt.Errorf("claim schedule week: %w", err)
	}
	return n == 1, nil
}

func (t txRepository) WeekSummary(ctx context.Context, weekStart event.Date) (WeekSummary, error) {
	row, err := t.q.GetScheduleWeekSummary(ctx, weekStart.Time())
	if err != nil {
		return WeekSummary{}, fmt.Errorf("get schedule week: %w", err)
	}
	return toSummary(row), nil
}

func toSummary(row db.GetScheduleWeekSummaryRow) WeekSummary {
	return WeekSummary{
		WeekStart:   event.DateFromDB(row.WeekStart),
		GeneratedAt: row.GeneratedAt,
		Sessions:    int(row.Sessions),
		Issues:      int(row.Issues),
	}
}

func (t txRepository) AddIssues(ctx context.Context, weekStart event.Date, issues []Issue) error {
	for _, is := range issues {
		err := t.q.AddScheduleIssue(ctx, db.AddScheduleIssueParams{
			WeekStart: weekStart.Time(),
			Kind:      db.ScheduleIssueKind(is.Kind),
			SongID:    is.SongID,
			EventID:   is.EventID,
		})
		if err != nil {
			return fmt.Errorf("add schedule issue: %w", err)
		}
	}
	return nil
}

// WeekData reads what one week's schedule is built from. Songs, players and
// free time come only from events that may rehearse during the week.
func (t txRepository) WeekData(ctx context.Context, weekStart event.Date) (WeekData, error) {
	d := WeekData{Players: map[uuid.UUID][]uuid.UUID{}, Earlier: map[uuid.UUID]int{}}

	events, err := t.q.ListEventsToSchedule(ctx, db.ListEventsToScheduleParams{
		WeekStart: weekStart.Time(), WeekEnd: addDays(weekStart, DaysPerWeek-1).Time(),
	})
	if err != nil {
		return WeekData{}, fmt.Errorf("list events to schedule: %w", err)
	}
	eventIDs := make([]uuid.UUID, 0, len(events))
	for _, e := range events {
		ed := EventDates{
			ID:                e.ID,
			RehearsalStart:    event.DateFromDB(e.RehearsalStartDate),
			Performance:       event.DateFromDB(e.PerformanceDate),
			WeekendRehearsals: e.WeekendRehearsals,
		}
		if e.DressRehearsalDate != nil {
			dress := event.DateFromDB(*e.DressRehearsalDate)
			ed.DressRehearsal = &dress
		}
		d.Events = append(d.Events, ed)
		eventIDs = append(eventIDs, e.ID)
	}

	rooms, err := t.q.ListRooms(ctx, false)
	if err != nil {
		return WeekData{}, fmt.Errorf("list rooms: %w", err)
	}
	for _, rm := range rooms {
		d.Rooms = append(d.Rooms, rm.ID)
	}
	if len(eventIDs) == 0 {
		return d, nil
	}

	songs, err := t.q.ListSongsOfEvents(ctx, eventIDs)
	if err != nil {
		return WeekData{}, fmt.Errorf("list songs: %w", err)
	}
	songIDs := make([]uuid.UUID, 0, len(songs))
	for _, sg := range songs {
		d.Songs = append(d.Songs, SongToSchedule{ID: sg.ID, EventID: sg.EventID, Important: sg.Important})
		songIDs = append(songIDs, sg.ID)
	}
	if len(songIDs) == 0 {
		return d, nil
	}

	players, err := t.q.ListActivePlayersOfSongs(ctx, songIDs)
	if err != nil {
		return WeekData{}, fmt.Errorf("list song players: %w", err)
	}
	seen := map[uuid.UUID]bool{}
	var userIDs []uuid.UUID
	for _, p := range players {
		d.Players[p.SongID] = append(d.Players[p.SongID], p.UserID)
		if !seen[p.UserID] {
			seen[p.UserID] = true
			userIDs = append(userIDs, p.UserID)
		}
	}

	earlier, err := t.q.CountEarlierSessions(ctx, db.CountEarlierSessionsParams{
		SongIds: songIDs, WeekStart: weekStart.Time(),
	})
	if err != nil {
		return WeekData{}, fmt.Errorf("count earlier sessions: %w", err)
	}
	for _, e := range earlier {
		d.Earlier[e.SongID] = int(e.Sessions)
	}

	if len(userIDs) == 0 {
		return d, nil
	}
	ranges, err := t.q.ListAvailabilityRanges(ctx, db.ListAvailabilityRangesParams{
		UserIds:  userIDs,
		FromDate: weekStart.Time(),
		ToDate:   addDays(weekStart, DaysPerWeek-1).Time(),
	})
	if err != nil {
		return WeekData{}, fmt.Errorf("list availability ranges: %w", err)
	}
	for _, rg := range ranges {
		d.Free = append(d.Free, FreeRange{
			UserID: rg.UserID,
			Date:   event.DateFromDB(rg.Date),
			Range:  Range{Start: int(rg.StartMinute), End: int(rg.EndMinute)},
		})
	}
	return d, nil
}

func (t txRepository) AddSessions(ctx context.Context, weekStart event.Date, sessions []PlannedSession) error {
	for _, s := range sessions {
		id, err := t.q.AddRehearsalSession(ctx, db.AddRehearsalSessionParams{
			WeekStart:   weekStart.Time(),
			SongID:      s.SongID,
			EventID:     s.EventID,
			RoomID:      s.RoomID,
			Date:        s.Date.Time(),
			StartMinute: int16(s.Time.Start),
			EndMinute:   int16(s.Time.End),
			Players:     int16(s.Players),
			Score:       s.Score,
		})
		if err != nil {
			return fmt.Errorf("add rehearsal session: %w", err)
		}
		for _, p := range []struct {
			ids       []uuid.UUID
			attending bool
		}{{s.Attendees, true}, {s.Absent, false}} {
			for _, userID := range p.ids {
				err := t.q.AddSessionPlayer(ctx, db.AddSessionPlayerParams{SessionID: id, UserID: userID, Attending: p.attending})
				if err != nil {
					return fmt.Errorf("add session player: %w", err)
				}
			}
		}
	}
	return nil
}

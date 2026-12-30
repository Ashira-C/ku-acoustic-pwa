package schedule

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/availability"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// ErrWeekNotLocked: the week's free time can still change (before Monday
// 06:00 Bangkok), so its schedule cannot be made yet.
var ErrWeekNotLocked = errors.New("schedule: week not locked yet")

// Rules for the scheduler settings (Phase 0: "System Settings" is the
// ADMIN's; decided 2026-12-23):
//   - the management team may read them (to understand a schedule)
//   - only the ADMIN changes or resets them
//   - no saved row means the defaults in DefaultSettings
//
// Writes trust the role in the access token: settings change nobody's
// account or rights.

// store is defined here, by the consumer, so tests can pass a fake.
type store interface {
	LoadSettings(ctx context.Context) (s Settings, updatedAt time.Time, found bool, err error)
	SaveSettings(ctx context.Context, s Settings) (time.Time, error)
	DeleteSettings(ctx context.Context) error
	InTx(ctx context.Context, fn func(tx txStore) error) error
	// MadeWeek returns the week's summary; found is false while the week
	// has no schedule.
	MadeWeek(ctx context.Context, weekStart event.Date) (s WeekSummary, found bool, err error)
	WeekIssues(ctx context.Context, weekStart event.Date) ([]IssueView, error)
	EventSessions(ctx context.Context, eventID uuid.UUID, weekStart event.Date) ([]SessionView, error)
}

// events gives the event as the caller may see it: cancelled events do not
// exist for members (event.ErrNotFound), the same rule as everywhere else.
type events interface {
	Get(ctx context.Context, actor auth.Principal, id uuid.UUID) (event.Event, error)
}

// txStore is what generating a week needs, inside one transaction.
type txStore interface {
	// ClaimWeek records that the week is being made; false means it was
	// made already (a second call waits for the first one to commit).
	ClaimWeek(ctx context.Context, weekStart event.Date) (bool, error)
	WeekData(ctx context.Context, weekStart event.Date) (WeekData, error)
	AddSessions(ctx context.Context, weekStart event.Date, sessions []PlannedSession) error
	AddIssues(ctx context.Context, weekStart event.Date, issues []Issue) error
	WeekSummary(ctx context.Context, weekStart event.Date) (WeekSummary, error)
}

type Service struct {
	store  store
	events events
	now    func() time.Time
	logger *slog.Logger
}

func NewService(s store, ev events, logger *slog.Logger) *Service {
	return &Service{store: s, events: ev, now: time.Now, logger: logger}
}

// SettingsView is what the settings page shows: the values in use, the
// defaults (to compare and to reset to), and whether the ADMIN changed them.
type SettingsView struct {
	Settings Settings `json:"settings"`
	Defaults Settings `json:"defaults"`
	// Customized: the ADMIN saved settings; false means the defaults apply.
	Customized bool `json:"customized"`
	// UpdatedAt is when they were last saved (nil while not customized).
	UpdatedAt *time.Time `json:"updated_at"`
}

// Current is the settings the scheduler uses now.
func (s *Service) Current(ctx context.Context) (Settings, error) {
	v, err := s.view(ctx)
	return v.Settings, err
}

// GetSettings shows the settings to the management team.
func (s *Service) GetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error) {
	if !actor.Role.AtLeast(auth.RoleManager) {
		return SettingsView{}, auth.ErrForbidden
	}
	return s.view(ctx)
}

// SaveSettings replaces every setting (ADMIN).
func (s *Service) SaveSettings(ctx context.Context, actor auth.Principal, in Settings) (SettingsView, error) {
	if !actor.Role.AtLeast(auth.RoleAdmin) {
		return SettingsView{}, auth.ErrForbidden
	}
	if err := in.Validate(); err != nil {
		return SettingsView{}, err
	}
	at, err := s.store.SaveSettings(ctx, in)
	if err != nil {
		return SettingsView{}, err
	}
	s.logger.InfoContext(ctx, "schedule settings saved",
		slog.String("by_user_id", actor.UserID.String()),
		slog.Any("settings", in),
	)
	return SettingsView{Settings: in, Defaults: DefaultSettings(), Customized: true, UpdatedAt: &at}, nil
}

// ResetSettings goes back to the defaults (ADMIN). Resetting when nothing
// was saved changes nothing, so it is safe to repeat.
func (s *Service) ResetSettings(ctx context.Context, actor auth.Principal) (SettingsView, error) {
	if !actor.Role.AtLeast(auth.RoleAdmin) {
		return SettingsView{}, auth.ErrForbidden
	}
	if err := s.store.DeleteSettings(ctx); err != nil {
		return SettingsView{}, err
	}
	s.logger.InfoContext(ctx, "schedule settings reset to defaults",
		slog.String("by_user_id", actor.UserID.String()),
	)
	return SettingsView{Settings: DefaultSettings(), Defaults: DefaultSettings()}, nil
}

func (s *Service) view(ctx context.Context) (SettingsView, error) {
	saved, at, found, err := s.store.LoadSettings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	v := SettingsView{Settings: DefaultSettings(), Defaults: DefaultSettings()}
	if found {
		v.Settings, v.Customized, v.UpdatedAt = saved, true, &at
	}
	return v, nil
}

// WeekSummary describes a week whose schedule has been made.
type WeekSummary struct {
	WeekStart   event.Date `json:"week_start"`
	GeneratedAt time.Time  `json:"generated_at"`
	Sessions    int        `json:"sessions"`
	// Issues is how many problems were found (see WeekStatus for the list).
	Issues int `json:"issues"`
}

// GenerateResult is the answer to the weekly job.
type GenerateResult struct {
	WeekSummary
	// Created: this call made the schedule; false means it existed already
	// and nothing changed.
	Created bool `json:"created"`
}

// GenerateWeek makes the schedule of the current week (Bangkok time). It
// is called by the scheduled job on Monday at 06:00, when the week's free
// time locks, and is idempotent: once a week is made, calling again only
// reports it. The week, its sessions and who attends them are written in
// one transaction, so a failure leaves nothing half made and a retry
// starts over.
func (s *Service) GenerateWeek(ctx context.Context) (GenerateResult, error) {
	now := s.now()
	weekStart := availability.MondayOf(event.DateIn(now, event.Bangkok))
	if now.Before(availability.LockedAt(weekStart)) {
		return GenerateResult{}, ErrWeekNotLocked
	}
	settings, err := s.Current(ctx)
	if err != nil {
		return GenerateResult{}, err
	}

	var res GenerateResult
	var issues []Issue
	err = s.store.InTx(ctx, func(tx txStore) error {
		claimed, err := tx.ClaimWeek(ctx, weekStart)
		if err != nil {
			return err
		}
		if claimed {
			data, err := tx.WeekData(ctx, weekStart)
			if err != nil {
				return err
			}
			in := buildInput(weekStart, data, settings)
			sessions := Plan(in)
			if err := tx.AddSessions(ctx, weekStart, datedSessions(weekStart, sessions)); err != nil {
				return err
			}
			issues = findIssues(in, sessions)
			if err := tx.AddIssues(ctx, weekStart, issues); err != nil {
				return err
			}
		}
		sum, err := tx.WeekSummary(ctx, weekStart)
		if err != nil {
			return err
		}
		res = GenerateResult{WeekSummary: sum, Created: claimed}
		return nil
	})
	if err != nil {
		return GenerateResult{}, err
	}

	if res.Created {
		kinds := map[IssueKind]int{}
		for _, is := range issues {
			kinds[is.Kind]++
		}
		s.logger.InfoContext(ctx, "weekly schedule generated",
			slog.String("week_start", weekStart.String()),
			slog.Int("sessions", res.Sessions),
			slog.Int("issues", len(issues)),
			slog.Bool("no_rooms", kinds[IssueNoRooms] > 0),
			slog.Int("songs_unscheduled", kinds[IssueSongUnscheduled]),
			slog.Int("songs_without_players", kinds[IssueSongWithoutPlayers]),
		)
	} else {
		s.logger.InfoContext(ctx, "weekly schedule already generated",
			slog.String("week_start", weekStart.String()),
		)
	}
	return res, nil
}

// WeekState tells the management team whether a week's schedule is there.
type WeekState string

const (
	// WeekNotLocked: free time can still change; the schedule comes on
	// Monday at 06:00.
	WeekNotLocked WeekState = "NOT_LOCKED"
	// WeekWaiting: locked, and the job may still be running (GitHub's
	// scheduled jobs can start late, and Render takes a minute to wake).
	WeekWaiting WeekState = "WAITING"
	// WeekMissing: the schedule should exist by now but does not: the job
	// failed or did not run. The management team arranges the week by hand.
	WeekMissing WeekState = "MISSING"
	// WeekGenerated: the schedule exists (it may still have issues).
	WeekGenerated WeekState = "GENERATED"
)

// missingAfter: how long after the lock a week without a schedule counts as
// failed. Long enough for a late GitHub job and Render waking up, short
// enough that the team still has the whole day (rehearsals are evenings).
const missingAfter = time.Hour

// IssueView is an issue with the names the management team knows.
type IssueView struct {
	Kind       IssueKind  `json:"kind"`
	SongID     *uuid.UUID `json:"song_id"`
	SongTitle  *string    `json:"song_title"`
	EventID    *uuid.UUID `json:"event_id"`
	EventTitle *string    `json:"event_title"`
}

// WeekStatus is what the management team sees about one week's schedule.
type WeekStatus struct {
	WeekStart   event.Date  `json:"week_start"`
	LocksAt     time.Time   `json:"locks_at"`
	State       WeekState   `json:"state"`
	GeneratedAt *time.Time  `json:"generated_at"`
	Sessions    int         `json:"sessions"`
	Issues      []IssueView `json:"issues"`
}

// WeekStatus reports whether a week's schedule was made and what went
// wrong (management team). rawWeek is any day of the week; empty means the
// current week in Bangkok. A failed job leaves no row behind, so "missing"
// is worked out here from the time rather than recorded by the job.
func (s *Service) WeekStatus(ctx context.Context, actor auth.Principal, rawWeek string) (WeekStatus, error) {
	if !actor.Role.AtLeast(auth.RoleManager) {
		return WeekStatus{}, auth.ErrForbidden
	}
	now := s.now()
	weekStart, err := parseWeek(rawWeek, now)
	if err != nil {
		return WeekStatus{}, err
	}
	locksAt := availability.LockedAt(weekStart)
	st := WeekStatus{WeekStart: weekStart, LocksAt: locksAt.In(event.Bangkok), Issues: []IssueView{}}

	sum, found, err := s.store.MadeWeek(ctx, weekStart)
	if err != nil {
		return WeekStatus{}, err
	}
	switch {
	case found:
		st.State, st.GeneratedAt, st.Sessions = WeekGenerated, &sum.GeneratedAt, sum.Sessions
		if st.Issues, err = s.store.WeekIssues(ctx, weekStart); err != nil {
			return WeekStatus{}, err
		}
	case now.Before(locksAt):
		st.State = WeekNotLocked
	case now.Before(locksAt.Add(missingAfter)):
		st.State = WeekWaiting
	default:
		st.State = WeekMissing
	}
	return st, nil
}

// parseWeek reads ?week= (any day of the week, YYYY-MM-DD); empty means
// the current week in Bangkok.
func parseWeek(raw string, now time.Time) (event.Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return availability.MondayOf(event.DateIn(now, event.Bangkok)), nil
	}
	d, err := event.ParseDate(raw)
	if err != nil {
		return event.Date{}, invalid("week", "must be a date like 2027-01-11")
	}
	return availability.MondayOf(d), nil
}

// EventWeek is one event's rehearsal schedule for the week containing
// rawWeek (empty: this week in Bangkok). Members see a cancelled event as
// not found and see no sessions until the song list is announced.
func (s *Service) EventWeek(ctx context.Context, actor auth.Principal, eventID uuid.UUID, rawWeek string) (EventWeek, error) {
	weekStart, err := parseWeek(rawWeek, s.now())
	if err != nil {
		return EventWeek{}, err
	}
	e, err := s.events.Get(ctx, actor, eventID)
	if err != nil {
		return EventWeek{}, err
	}
	w := EventWeek{
		EventID:        e.ID,
		WeekStart:      weekStart,
		SongsPublished: e.SongsPublishedAt != nil,
		Sessions:       []SessionView{},
	}
	sum, found, err := s.store.MadeWeek(ctx, weekStart)
	if err != nil {
		return EventWeek{}, err
	}
	if found {
		w.Generated, w.GeneratedAt = true, &sum.GeneratedAt
	}
	if !found || (!w.SongsPublished && !actor.Role.AtLeast(auth.RoleManager)) {
		return w, nil
	}
	if w.Sessions, err = s.store.EventSessions(ctx, e.ID, weekStart); err != nil {
		return EventWeek{}, err
	}
	return w, nil
}

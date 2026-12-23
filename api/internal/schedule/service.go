package schedule

import (
	"context"
	"errors"
	"log/slog"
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
}

// txStore is what generating a week needs, inside one transaction.
type txStore interface {
	// ClaimWeek records that the week is being made; false means it was
	// made already (a second call waits for the first one to commit).
	ClaimWeek(ctx context.Context, weekStart event.Date) (bool, error)
	WeekData(ctx context.Context, weekStart event.Date) (WeekData, error)
	AddSessions(ctx context.Context, weekStart event.Date, sessions []PlannedSession) error
	WeekSummary(ctx context.Context, weekStart event.Date) (WeekSummary, error)
}

type Service struct {
	store  store
	now    func() time.Time
	logger *slog.Logger
}

func NewService(s store, logger *slog.Logger) *Service {
	return &Service{store: s, now: time.Now, logger: logger}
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
	var songs, unscheduled int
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
			songs, unscheduled = countSongs(in.Songs, sessions)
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
		s.logger.InfoContext(ctx, "weekly schedule generated",
			slog.String("week_start", weekStart.String()),
			slog.Int("sessions", res.Sessions),
			slog.Int("songs", songs),
			slog.Int("songs_without_session", unscheduled),
		)
	} else {
		s.logger.InfoContext(ctx, "weekly schedule already generated",
			slog.String("week_start", weekStart.String()),
		)
	}
	return res, nil
}

// countSongs counts the songs that could rehearse this week (players and
// at least one allowed day) and how many of them got no session.
func countSongs(songs []Song, sessions []Session) (total, without int) {
	booked := map[uuid.UUID]bool{}
	for _, s := range sessions {
		booked[s.SongID] = true
	}
	for _, sg := range songs {
		if len(sg.Players) == 0 || sg.Days == ([DaysPerWeek]bool{}) {
			continue
		}
		total++
		if !booked[sg.ID] {
			without++
		}
	}
	return total, without
}

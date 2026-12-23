package schedule

import (
	"context"
	"log/slog"
	"time"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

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
}

type Service struct {
	store  store
	logger *slog.Logger
}

func NewService(s store, logger *slog.Logger) *Service {
	return &Service{store: s, logger: logger}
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

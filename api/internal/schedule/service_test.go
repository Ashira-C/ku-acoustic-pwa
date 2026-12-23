package schedule

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// fakeStore keeps at most one saved Settings, like the single-row table.
type fakeStore struct {
	saved   *Settings
	savedAt time.Time
	saves   int
}

func (f *fakeStore) LoadSettings(context.Context) (Settings, time.Time, bool, error) {
	if f.saved == nil {
		return Settings{}, time.Time{}, false, nil
	}
	return *f.saved, f.savedAt, true, nil
}

func (f *fakeStore) SaveSettings(_ context.Context, s Settings) (time.Time, error) {
	f.saved, f.savedAt = &s, time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	f.saves++
	return f.savedAt, nil
}

func (f *fakeStore) DeleteSettings(context.Context) error {
	f.saved = nil
	return nil
}

var (
	ctx     = context.Background()
	member  = auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	manager = auth.Principal{UserID: uuid.New(), Role: auth.RoleManager}
	admin   = auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin}
)

func newService() (*Service, *fakeStore) {
	st := &fakeStore{}
	return NewService(st, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func customSettings() Settings {
	s := DefaultSettings()
	s.Weights.Mark = 25
	s.Thresholds.Normal = 0.66
	s.Limits = Limits{PerWeek: 3, PerDay: 2}
	return s
}

func TestSettingsDefaultsUntilSaved(t *testing.T) {
	svc, _ := newService()

	v, err := svc.GetSettings(ctx, manager)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), v.Settings)
	assert.Equal(t, DefaultSettings(), v.Defaults)
	assert.False(t, v.Customized)
	assert.Nil(t, v.UpdatedAt)

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), cur)
}

func TestSaveSettings(t *testing.T) {
	svc, st := newService()

	v, err := svc.SaveSettings(ctx, admin, customSettings())
	require.NoError(t, err)
	assert.Equal(t, customSettings(), v.Settings)
	assert.Equal(t, DefaultSettings(), v.Defaults, "defaults stay for comparison")
	assert.True(t, v.Customized)
	require.NotNil(t, v.UpdatedAt)

	got, err := svc.GetSettings(ctx, manager)
	require.NoError(t, err)
	assert.Equal(t, v, got, "what was saved is what is read back")

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, customSettings(), cur, "the scheduler uses the saved settings")

	bad := customSettings()
	bad.Thresholds.Important = 0.9 // above normal (0.66)
	_, err = svc.SaveSettings(ctx, admin, bad)
	var verr *ValidationError
	require.ErrorAs(t, err, &verr)
	assert.Equal(t, "thresholds.important", verr.Field)
	assert.Equal(t, 1, st.saves, "nothing saved when the values are wrong")
}

func TestResetSettings(t *testing.T) {
	svc, _ := newService()
	_, err := svc.SaveSettings(ctx, admin, customSettings())
	require.NoError(t, err)

	v, err := svc.ResetSettings(ctx, admin)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), v.Settings)
	assert.False(t, v.Customized)

	cur, err := svc.Current(ctx)
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings(), cur)

	_, err = svc.ResetSettings(ctx, admin)
	assert.NoError(t, err, "resetting again is harmless")
}

func TestSettingsRoles(t *testing.T) {
	svc, _ := newService()

	_, err := svc.GetSettings(ctx, member)
	assert.ErrorIs(t, err, auth.ErrForbidden, "members do not see the settings")
	_, err = svc.SaveSettings(ctx, manager, customSettings())
	assert.ErrorIs(t, err, auth.ErrForbidden, "only the ADMIN changes them")
	_, err = svc.ResetSettings(ctx, manager)
	assert.ErrorIs(t, err, auth.ErrForbidden, "only the ADMIN resets them")
}

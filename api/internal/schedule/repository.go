package schedule

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	q *db.Queries
}

func NewRepository(q *db.Queries) *Repository {
	return &Repository{q: q}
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

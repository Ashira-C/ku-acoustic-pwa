package schedule

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultSettingsAreValid(t *testing.T) {
	assert.NoError(t, DefaultSettings().Validate())
}

func TestWeightsValidate(t *testing.T) {
	tests := []struct {
		name      string
		change    func(w *Weights)
		wantField string // "" = valid
	}{
		{"defaults", func(w *Weights) {}, ""},
		{"bonuses and penalty switched off", func(w *Weights) { w.Mark, w.Fairness, w.Practiced = 0, 0, 0 }, ""},
		{"decimals", func(w *Weights) { w.Mark = 12.5 }, ""},
		{"availability must count", func(w *Weights) { w.Availability = 0 }, "weights.availability"},
		{"negative bonus", func(w *Weights) { w.Mark = -5 }, "weights.mark"},
		{"negative penalty", func(w *Weights) { w.Practiced = -1 }, "weights.practiced"},
		{"typo with extra zeros", func(w *Weights) { w.Fairness = 10000 }, "weights.fairness"},
		{"not a number", func(w *Weights) { w.Availability = math.NaN() }, "weights.availability"},
		{"infinite", func(w *Weights) { w.Mark = math.Inf(1) }, "weights.mark"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := DefaultWeights()
			tt.change(&w)
			err := w.Validate()
			if tt.wantField == "" {
				assert.NoError(t, err)
				return
			}
			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.wantField, verr.Field)
		})
	}
}

func TestSettingsValidateNamesTheField(t *testing.T) {
	s := DefaultSettings()
	s.Limits.PerDay = 3 // more than PerWeek (2)
	var verr *ValidationError
	require.ErrorAs(t, s.Validate(), &verr)
	assert.Equal(t, "limits.per_day", verr.Field)

	s = DefaultSettings()
	s.Thresholds.Normal = 0.5
	require.ErrorAs(t, s.Validate(), &verr)
	assert.Equal(t, "thresholds.normal", verr.Field)
}

func TestSettingsValidateChecksWeights(t *testing.T) {
	s := DefaultSettings()
	s.Weights.Practiced = -1
	var verr *ValidationError
	require.ErrorAs(t, s.Validate(), &verr)
	assert.Equal(t, "weights.practiced: must not be negative", verr.Error(), "the handler sends this as the message")
}

// The frontend (lib/schedule.ts) reads these exact names.
func TestSettingsJSON(t *testing.T) {
	b, err := json.Marshal(DefaultSettings())
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"weights": {"availability": 100, "mark": 10, "fairness": 10, "practiced": 20},
		"thresholds": {"normal": 0.75, "important": 0.6},
		"limits": {"per_week": 2, "per_day": 2}
	}`, string(b))
}

func TestClockTimeJSON(t *testing.T) {
	b, err := json.Marshal([]ClockTime{360, ClockTime(hm(17, 30)), 1440})
	require.NoError(t, err)
	assert.Equal(t, `["06:00","17:30","24:00"]`, string(b))
}

package schedule

import (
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

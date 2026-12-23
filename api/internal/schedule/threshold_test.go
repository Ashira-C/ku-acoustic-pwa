package schedule

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMinFree(t *testing.T) {
	th := DefaultThresholds()
	tests := []struct {
		players   int
		important bool
		want      int
	}{
		{1, false, 1},
		{2, false, 2},
		{3, false, 3}, // 2.25 rounds up: a three-player song needs everyone
		{4, false, 3},
		{5, false, 4},
		{8, false, 6},
		{1, true, 1},
		{2, true, 2},
		{3, true, 2}, // 1.8 rounds up to 2
		{4, true, 3}, // 2.4 rounds up to 3
		{5, true, 3}, // exactly 3.0 stays 3
		{10, true, 6},
		{0, false, 1}, // a song without players can never be booked
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, th.MinFree(tt.players, tt.important),
			"players=%d important=%v", tt.players, tt.important)
	}
}

func TestMinFreeExactShares(t *testing.T) {
	// Shares that are not exact in binary must not push the count up by one.
	th := Thresholds{Normal: 0.7, Important: 0.6}
	assert.Equal(t, 7, th.MinFree(10, false))
	assert.Equal(t, 3, th.MinFree(5, true))
	assert.Equal(t, 6, th.MinFree(10, true))
}

func TestEnough(t *testing.T) {
	th := DefaultThresholds()
	tests := []struct {
		name string
		f    Factors
		want bool
	}{
		{"whole band", Factors{Players: 4, Free: 4}, true},
		{"three of four", Factors{Players: 4, Free: 3}, true},
		{"two of four", Factors{Players: 4, Free: 2}, false},
		{"three of five, normal song", Factors{Players: 5, Free: 3}, false},
		{"three of five, important song", Factors{Players: 5, Free: 3, Important: true}, true},
		{"two of three, normal song", Factors{Players: 3, Free: 2}, false},
		{"two of three, important song", Factors{Players: 3, Free: 2, Important: true}, true},
		{"one of two, important song", Factors{Players: 2, Free: 1, Important: true}, false},
		{"song without players", Factors{Players: 0, Free: 0}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, th.Enough(tt.f))
		})
	}
}

func TestThresholdsValidate(t *testing.T) {
	tests := []struct {
		name string
		th   Thresholds
		ok   bool
	}{
		{"defaults", DefaultThresholds(), true},
		{"everyone for every song", Thresholds{Normal: 1, Important: 1}, true},
		{"same share for both", Thresholds{Normal: 0.7, Important: 0.7}, true},
		{"exactly half is not most of the band", Thresholds{Normal: 0.75, Important: 0.5}, false},
		{"above 1", Thresholds{Normal: 1.2, Important: 0.6}, false},
		{"important above normal", Thresholds{Normal: 0.6, Important: 0.75}, false},
		{"zero", Thresholds{}, false},
		{"not a number", Thresholds{Normal: math.NaN(), Important: 0.6}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.th.Validate()
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

package schedule

import "fmt"

// Limits cap how many sessions one song gets, so a song whose players are
// often free does not take every room.
type Limits struct {
	// PerWeek is the most sessions a song gets in one week.
	PerWeek int
	// PerDay is the most sessions a song gets on one day. Two back-to-back
	// sessions are a 3-hour rehearsal (the second in another room).
	PerDay int
}

// DefaultLimits: two sessions a week, at most two of them on the same day.
func DefaultLimits() Limits { return Limits{PerWeek: 2, PerDay: 2} }

// Validate checks values the ADMIN may set. The upper bounds only stop
// typos: there are never more than 7 days or 12 sessions a day to give.
func (l Limits) Validate() error {
	if l.PerWeek < 1 || l.PerWeek > 14 {
		return fmt.Errorf("sessions per week must be between 1 and 14")
	}
	if l.PerDay < 1 || l.PerDay > 4 {
		return fmt.Errorf("sessions per day must be between 1 and 4")
	}
	if l.PerDay > l.PerWeek {
		return fmt.Errorf("sessions per day must not be more than sessions per week")
	}
	return nil
}

// Settings are everything the scheduler can be tuned with.
type Settings struct {
	Weights    Weights
	Thresholds Thresholds
	Limits     Limits
}

// DefaultSettings are used until the ADMIN changes them.
func DefaultSettings() Settings {
	return Settings{Weights: DefaultWeights(), Thresholds: DefaultThresholds(), Limits: DefaultLimits()}
}

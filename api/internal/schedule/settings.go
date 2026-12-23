package schedule

import "fmt"

// Limits cap how many sessions one song gets, so a song whose players are
// often free does not take every room.
type Limits struct {
	// PerWeek is the most sessions a song gets in one week.
	PerWeek int `json:"per_week"`
	// PerDay is the most sessions a song gets on one day. Two back-to-back
	// sessions are a 3-hour rehearsal (the second in another room).
	PerDay int `json:"per_day"`
}

// DefaultLimits: two sessions a week, at most two of them on the same day.
func DefaultLimits() Limits { return Limits{PerWeek: 2, PerDay: 2} }

// Validate checks values the ADMIN may set. The upper bounds only stop
// typos: there are never more than 7 days or 12 sessions a day to give.
func (l Limits) Validate() error {
	if l.PerWeek < 1 || l.PerWeek > 14 {
		return invalid("limits.per_week", "must be between 1 and 14")
	}
	if l.PerDay < 1 || l.PerDay > 4 {
		return invalid("limits.per_day", "must be between 1 and 4")
	}
	if l.PerDay > l.PerWeek {
		return invalid("limits.per_day", "must not be more than limits.per_week")
	}
	return nil
}

// Settings are everything the scheduler can be tuned with.
type Settings struct {
	Weights    Weights    `json:"weights"`
	Thresholds Thresholds `json:"thresholds"`
	Limits     Limits     `json:"limits"`
}

// DefaultSettings are used until the ADMIN changes them.
func DefaultSettings() Settings {
	return Settings{Weights: DefaultWeights(), Thresholds: DefaultThresholds(), Limits: DefaultLimits()}
}

// Validate checks every part; the first problem found is returned.
func (s Settings) Validate() error {
	if err := s.Weights.Validate(); err != nil {
		return err
	}
	if err := s.Thresholds.Validate(); err != nil {
		return err
	}
	return s.Limits.Validate()
}

// ValidationError tells the client which field is wrong and why.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Reason }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

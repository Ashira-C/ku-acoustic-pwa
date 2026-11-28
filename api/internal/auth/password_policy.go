package auth

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const minPasswordRunes = 8

// WeakPasswordError says why a new password was rejected; the message is safe to show.
type WeakPasswordError struct{ Reason string }

func (e *WeakPasswordError) Error() string { return "auth: weak password: " + e.Reason }

// IsWeakPassword reports whether err is a password-policy rejection.
func IsWeakPassword(err error) bool {
	var w *WeakPasswordError
	return errors.As(err, &w)
}

// ValidateNewPassword applies the policy for passwords being set (activation,
// reset, change). It follows NIST SP 800-63B: a minimum length and a few
// obvious bans, but no "must contain a symbol" rules, which push people
// toward predictable patterns like "Password1!".
func ValidateNewPassword(password, studentID string) error {
	switch {
	case !utf8.ValidString(password):
		return &WeakPasswordError{Reason: "password contains invalid characters"}
	case utf8.RuneCountInString(password) < minPasswordRunes:
		return &WeakPasswordError{Reason: "password must be at least 8 characters"}
	case len(password) > maxPasswordLen:
		// Same byte limit login enforces, so every valid password can log in.
		// Thai characters take 3 bytes each, so this is about 42 Thai characters.
		return &WeakPasswordError{Reason: "password is too long (max 128 bytes)"}
	case strings.TrimSpace(password) == "":
		return &WeakPasswordError{Reason: "password cannot be only spaces"}
	case studentID != "" && strings.Contains(password, studentID):
		return &WeakPasswordError{Reason: "password must not contain your student ID"}
	}
	return nil
}

package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateNewPassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		ok       bool
	}{
		{"8 ASCII characters", "abcdefgh", true},
		{"long passphrase", "correct horse battery staple", true},
		{"Thai passphrase", "รหัสผ่านดีมาก", true},
		{"7 characters", "abcdefg", false},
		{"only spaces", "          ", false},
		{"contains student ID", "pw6610000001x", false},
		{"128 bytes", strings.Repeat("a", 128), true},
		{"129 bytes", strings.Repeat("a", 129), false},
		{"invalid UTF-8", "abcdefg\xff", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNewPassword(tt.password, "6610000001")
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.True(t, IsWeakPassword(err), "want weak-password error, got %v", err)
			}
		})
	}
}

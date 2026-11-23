package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cheap params keep the test suite fast; the logic is identical.
var testParams = Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

func newTestHasher() *PasswordHasher { return NewPasswordHasher(testParams, 2) }

func TestHashAndVerify(t *testing.T) {
	ctx := context.Background()
	h := newTestHasher()

	encoded, err := h.Hash(ctx, "correct horse battery staple")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(encoded, "$argon2id$v=19$m=64,t=1,p=1$"))

	tests := []struct {
		name     string
		password string
		want     bool
	}{
		{"correct password", "correct horse battery staple", true},
		{"wrong password", "correct horse battery stapl", false},
		{"empty password", "", false},
		{"different case", "Correct horse battery staple", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := h.Verify(ctx, tt.password, encoded)
			require.NoError(t, err)
			assert.Equal(t, tt.want, ok)
		})
	}
}

func TestHashUsesRandomSalt(t *testing.T) {
	ctx := context.Background()
	h := newTestHasher()

	a, err := h.Hash(ctx, "same password")
	require.NoError(t, err)
	b, err := h.Hash(ctx, "same password")
	require.NoError(t, err)

	assert.NotEqual(t, a, b, "same password must not produce the same hash")
}

func TestVerifyUsesParamsStoredInHash(t *testing.T) {
	ctx := context.Background()
	old := NewPasswordHasher(testParams, 1)
	encoded, err := old.Hash(ctx, "pw")
	require.NoError(t, err)

	// A hasher with new defaults must still verify hashes made with old params.
	newer := NewPasswordHasher(Argon2Params{Memory: 128, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32}, 1)
	ok, err := newer.Verify(ctx, "pw", encoded)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.True(t, newer.NeedsRehash(encoded))
	assert.False(t, old.NeedsRehash(encoded))
}

func TestVerifyRejectsMalformedHash(t *testing.T) {
	ctx := context.Background()
	h := newTestHasher()

	tests := []struct {
		name    string
		encoded string
		wantErr error
	}{
		{"empty", "", ErrInvalidHash},
		{"bcrypt hash", "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234", ErrInvalidHash},
		{"argon2i not id", "$argon2i$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g", ErrInvalidHash},
		{"wrong version", "$argon2id$v=16$m=64,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g", ErrIncompatibleVersion},
		{"bad params", "$argon2id$v=19$m=x,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g", ErrInvalidHash},
		{"huge memory", "$argon2id$v=19$m=99999999,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2g", ErrInvalidHash},
		{"bad base64 salt", "$argon2id$v=19$m=64,t=1,p=1$!!!$aGFzaGhhc2g", ErrInvalidHash},
		{"missing hash", "$argon2id$v=19$m=64,t=1,p=1$c2FsdHNhbHQ$", ErrInvalidHash},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := h.Verify(ctx, "pw", tt.encoded)
			assert.False(t, ok)
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestHashRespectsContextWhenSlotsAreFull(t *testing.T) {
	h := NewPasswordHasher(testParams, 1)
	h.slots <- struct{}{} // occupy the only slot
	defer h.release()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := h.Hash(ctx, "pw")
	assert.True(t, errors.Is(err, context.DeadlineExceeded))
}

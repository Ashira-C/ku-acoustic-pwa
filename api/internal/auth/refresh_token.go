package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

const refreshTokenBytes = 32 // 256 bits of randomness

// encodedRefreshTokenLen is the length of 32 bytes in unpadded base64url.
var encodedRefreshTokenLen = base64.RawURLEncoding.EncodedLen(refreshTokenBytes)

// newRefreshToken returns the raw token (sent to the browser once, in a cookie)
// and its hash (the only thing stored in the database).
func newRefreshToken() (raw string, hash []byte, err error) {
	b := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("auth: read random refresh token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashRefreshToken(raw), nil
}

// hashRefreshToken uses plain SHA-256, not argon2: the token is 256 random bits,
// so it cannot be guessed, and a fast hash keeps every refresh cheap.
func hashRefreshToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// wellFormedRefreshToken rejects obvious junk before touching the database.
func wellFormedRefreshToken(raw string) bool {
	if len(raw) != encodedRefreshTokenLen {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

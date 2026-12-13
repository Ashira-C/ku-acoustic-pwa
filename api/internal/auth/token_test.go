package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSecret = "test-secret-at-least-32-bytes-long!!"

var testNow = time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)

func newTestAccessTokens(t *testing.T, now time.Time) *AccessTokens {
	t.Helper()
	a, err := NewAccessTokens(testSecret, 15*time.Minute)
	require.NoError(t, err)
	a.now = func() time.Time { return now }
	return a
}

func TestNewAccessTokensRejectsBadConfig(t *testing.T) {
	_, err := NewAccessTokens("too-short", 15*time.Minute)
	assert.Error(t, err)

	_, err = NewAccessTokens(testSecret, 0)
	assert.Error(t, err)
}

func TestAccessTokenRoundTrip(t *testing.T) {
	a := newTestAccessTokens(t, testNow)
	want := Principal{UserID: uuid.New(), Role: RoleManager}

	token, exp, err := a.Issue(want)
	require.NoError(t, err)
	assert.Equal(t, testNow.Add(15*time.Minute), exp)

	got, err := a.Verify(token)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestAccessTokenExpiry(t *testing.T) {
	issuer := newTestAccessTokens(t, testNow)
	token, _, err := issuer.Issue(Principal{UserID: uuid.New(), Role: RoleMember})
	require.NoError(t, err)

	tests := []struct {
		name    string
		after   time.Duration
		wantErr bool
	}{
		{"just issued", 0, false},
		{"one minute before expiry", 14 * time.Minute, false},
		{"inside clock leeway", 15*time.Minute + 20*time.Second, false},
		{"past leeway", 15*time.Minute + 31*time.Second, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verifier := newTestAccessTokens(t, testNow.Add(tt.after))
			_, err := verifier.Verify(token)
			if tt.wantErr {
				assert.ErrorIs(t, err, ErrInvalidAccessToken)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// sign builds a token by hand so tests can forge the cases Issue never produces.
func sign(t *testing.T, method jwt.SigningMethod, key any, claims accessClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	require.NoError(t, err)
	return s
}

func validClaims() accessClaims {
	return accessClaims{
		Role: RoleMember,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(testNow),
			ExpiresAt: jwt.NewNumericDate(testNow.Add(15 * time.Minute)),
		},
	}
}

func TestVerifyRejectsForgedTokens(t *testing.T) {
	a := newTestAccessTokens(t, testNow)

	wrongIssuer := validClaims()
	wrongIssuer.Issuer = "someone-else"

	noExpiry := validClaims()
	noExpiry.ExpiresAt = nil

	badSubject := validClaims()
	badSubject.Subject = "not-a-uuid"

	badRole := validClaims()
	badRole.Role = "SUPERUSER"

	futureIssued := validClaims()
	futureIssued.IssuedAt = jwt.NewNumericDate(testNow.Add(time.Hour))

	// Same signature, but the payload is swapped for one claiming ADMIN.
	good := sign(t, jwt.SigningMethodHS256, []byte(testSecret), validClaims())
	escalated := validClaims()
	escalated.Role = RoleAdmin
	forged := sign(t, jwt.SigningMethodHS256, []byte(testSecret), escalated)
	goodParts := strings.Split(good, ".")
	forgedParts := strings.Split(forged, ".")
	tampered := goodParts[0] + "." + forgedParts[1] + "." + goodParts[2]

	tests := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"garbage", "not.a.jwt"},
		{"wrong secret", sign(t, jwt.SigningMethodHS256, []byte("another-secret-that-is-32-bytes!!!"), validClaims())},
		{"HS512 with same secret", sign(t, jwt.SigningMethodHS512, []byte(testSecret), validClaims())},
		{"alg none", sign(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, validClaims())},
		{"wrong issuer", sign(t, jwt.SigningMethodHS256, []byte(testSecret), wrongIssuer)},
		{"no expiry", sign(t, jwt.SigningMethodHS256, []byte(testSecret), noExpiry)},
		{"subject not a uuid", sign(t, jwt.SigningMethodHS256, []byte(testSecret), badSubject)},
		{"unknown role", sign(t, jwt.SigningMethodHS256, []byte(testSecret), badRole)},
		{"issued in the future", sign(t, jwt.SigningMethodHS256, []byte(testSecret), futureIssued)},
		{"payload swapped, old signature", tampered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := a.Verify(tt.token)
			assert.ErrorIs(t, err, ErrInvalidAccessToken)
		})
	}
}

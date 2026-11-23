package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Role mirrors the user_role enum. Kept here so auth does not depend on sqlc types.
type Role string

const (
	RoleMember  Role = "MEMBER"
	RoleManager Role = "MANAGER"
	RoleAdmin   Role = "ADMIN"
)

func (r Role) Valid() bool {
	return r == RoleMember || r == RoleManager || r == RoleAdmin
}

const (
	tokenIssuer = "ku-acoustic-api"
	// Small allowance for clock differences between machines.
	clockLeeway = 30 * time.Second
	// HS256 needs a key at least as long as its 256-bit output.
	minSecretBytes = 32
)

var ErrInvalidAccessToken = errors.New("auth: invalid access token")

// Principal is who is making the request, taken from a verified access token.
type Principal struct {
	UserID uuid.UUID
	Role   Role
}

type accessClaims struct {
	Role Role `json:"role"`
	jwt.RegisteredClaims
}

// AccessTokens issues and verifies short-lived JWT access tokens (HS256).
type AccessTokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

func NewAccessTokens(secret string, ttl time.Duration) (*AccessTokens, error) {
	if len(secret) < minSecretBytes {
		return nil, fmt.Errorf("auth: JWT secret must be at least %d bytes", minSecretBytes)
	}
	if ttl <= 0 {
		return nil, errors.New("auth: access token TTL must be positive")
	}
	return &AccessTokens{secret: []byte(secret), ttl: ttl, now: time.Now}, nil
}

// Issue returns a signed token and the moment it expires.
func (a *AccessTokens) Issue(p Principal) (string, time.Time, error) {
	now := a.now()
	exp := now.Add(a.ttl)

	claims := accessClaims{
		Role: p.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   p.UserID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: sign access token: %w", err)
	}
	return signed, exp, nil
}

// Verify checks signature, algorithm, issuer and expiry, then returns the principal.
// Every failure maps to ErrInvalidAccessToken so callers cannot leak the reason.
func (a *AccessTokens) Verify(token string) (Principal, error) {
	var claims accessClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return a.secret, nil },
		// Accept HS256 only: blocks "alg": "none" and algorithm-confusion attacks.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(clockLeeway),
		jwt.WithTimeFunc(a.now),
	)
	if err != nil {
		return Principal{}, ErrInvalidAccessToken
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil || !claims.Role.Valid() {
		return Principal{}, ErrInvalidAccessToken
	}
	return Principal{UserID: userID, Role: claims.Role}, nil
}

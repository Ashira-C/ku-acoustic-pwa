package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrInvalidRefreshToken: unknown, malformed, expired or revoked token
	// (session ended), or the account can no longer sign in.
	// Handler: 401 and clear the cookie.
	ErrInvalidRefreshToken = errors.New("auth: invalid refresh token")
	// ErrRefreshTokenRotated: the token was rotated a moment ago (another tab
	// refreshed first). Handler: 401 but keep the cookie; the browser already
	// holds the new token, so the frontend simply retries once.
	ErrRefreshTokenRotated = errors.New("auth: refresh token already rotated")
	// ErrRefreshTokenReused: a token rotated long ago was presented again,
	// which means it was copied. The whole family has been revoked.
	// Handler: 401, clear the cookie, and log it as a security event.
	ErrRefreshTokenReused = errors.New("auth: refresh token reuse detected")

	// errTokenNotFound / errTokenNotActive are returned by the store.
	errTokenNotFound  = errors.New("auth: refresh token not found")
	errTokenNotActive = errors.New("auth: refresh token not active")
)

// refreshRecord is one row of refresh_tokens, without the hash.
type refreshRecord struct {
	UserID    uuid.UUID
	FamilyID  uuid.UUID
	ExpiresAt time.Time
	RotatedAt *time.Time // replaced by a newer token in the same family
	RevokedAt *time.Time // session ended (logout, reuse, account disabled)
}

// refreshStore is defined by the consumer (this service) so tests can use a fake.
type refreshStore interface {
	Create(ctx context.Context, userID, familyID uuid.UUID, hash []byte, expiresAt time.Time) error
	GetByHash(ctx context.Context, hash []byte) (refreshRecord, error)
	// Rotate marks the active token oldHash as rotated and inserts newHash in the
	// same family with the same expiry, in one transaction. Returns errTokenNotActive
	// if oldHash is no longer active (e.g. a concurrent refresh won).
	Rotate(ctx context.Context, oldHash, newHash []byte, now time.Time) error
	RevokeFamily(ctx context.Context, familyID uuid.UUID, now time.Time) error
	RevokeAllForUser(ctx context.Context, userID uuid.UUID, now time.Time) error
	DeleteExpiredForUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}

// sessionUser is the part of a user that decides whether they may hold a session.
type sessionUser struct {
	ID        uuid.UUID
	Role      Role
	CanSignIn bool // status ACTIVE and account activated (has a password)
}

type userLookup interface {
	GetSessionUser(ctx context.Context, id uuid.UUID) (sessionUser, error)
}

// TokenPair is what a successful login or refresh returns.
type TokenPair struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}

type SessionConfig struct {
	RefreshTTL time.Duration // family lifetime, counted from login
	ReuseGrace time.Duration // window in which an already-rotated token is treated as a tab race
}

// Sessions manages refresh-token families and issues access tokens.
type Sessions struct {
	store  refreshStore
	users  userLookup
	access *AccessTokens
	cfg    SessionConfig
	now    func() time.Time
}

func NewSessions(store refreshStore, users userLookup, access *AccessTokens, cfg SessionConfig) *Sessions {
	return &Sessions{store: store, users: users, access: access, cfg: cfg, now: time.Now}
}

// Start begins a new session (new family) for a user who has just proven
// their identity, e.g. after a correct password at login.
func (s *Sessions) Start(ctx context.Context, p Principal) (TokenPair, error) {
	now := s.now()

	// Housekeeping here, not on every refresh: login is rare, so this stays cheap.
	if err := s.store.DeleteExpiredForUser(ctx, p.UserID, now); err != nil {
		return TokenPair{}, fmt.Errorf("delete expired refresh tokens: %w", err)
	}

	raw, hash, err := newRefreshToken()
	if err != nil {
		return TokenPair{}, err
	}
	familyID, err := uuid.NewV7()
	if err != nil {
		return TokenPair{}, fmt.Errorf("new family id: %w", err)
	}
	expiresAt := now.Add(s.cfg.RefreshTTL)

	if err := s.store.Create(ctx, p.UserID, familyID, hash, expiresAt); err != nil {
		return TokenPair{}, fmt.Errorf("create refresh token: %w", err)
	}
	return s.pair(p, raw, expiresAt)
}

// Refresh exchanges a refresh token for a new pair (rotation).
// The new access token carries the user's current role, so role changes
// take effect at the next refresh at the latest.
func (s *Sessions) Refresh(ctx context.Context, raw string) (TokenPair, error) {
	if !wellFormedRefreshToken(raw) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	hash := hashRefreshToken(raw)
	now := s.now()

	rec, err := s.store.GetByHash(ctx, hash)
	if errors.Is(err, errTokenNotFound) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, fmt.Errorf("get refresh token: %w", err)
	}

	if !rec.ExpiresAt.After(now) {
		return TokenPair{}, ErrInvalidRefreshToken
	}

	if rec.RevokedAt != nil {
		// The session was ended on purpose; nothing more to revoke.
		return TokenPair{}, ErrInvalidRefreshToken
	}

	if rec.RotatedAt != nil {
		if now.Sub(*rec.RotatedAt) <= s.cfg.ReuseGrace {
			return TokenPair{}, ErrRefreshTokenRotated
		}
		// Replaced long ago yet used again: someone copied it. Treat as theft.
		if err := s.store.RevokeFamily(ctx, rec.FamilyID, now); err != nil {
			return TokenPair{}, fmt.Errorf("revoke family after reuse: %w", err)
		}
		return TokenPair{}, ErrRefreshTokenReused
	}

	user, err := s.users.GetSessionUser(ctx, rec.UserID)
	if err != nil {
		return TokenPair{}, fmt.Errorf("get session user: %w", err)
	}
	if !user.CanSignIn {
		// Deactivated or reset since login: end every session they still have.
		if err := s.store.RevokeAllForUser(ctx, user.ID, now); err != nil {
			return TokenPair{}, fmt.Errorf("revoke sessions of inactive user: %w", err)
		}
		return TokenPair{}, ErrInvalidRefreshToken
	}

	newRaw, newHash, err := newRefreshToken()
	if err != nil {
		return TokenPair{}, err
	}
	err = s.store.Rotate(ctx, hash, newHash, now)
	if errors.Is(err, errTokenNotActive) {
		// Lost a race against another request that rotated this token just now.
		return TokenPair{}, ErrRefreshTokenRotated
	}
	if err != nil {
		return TokenPair{}, fmt.Errorf("rotate refresh token: %w", err)
	}

	return s.pair(Principal{UserID: user.ID, Role: user.Role}, newRaw, rec.ExpiresAt)
}

// Logout ends the session (family) the token belongs to.
// An unknown or malformed token is not an error: the user is logged out either way.
func (s *Sessions) Logout(ctx context.Context, raw string) error {
	if !wellFormedRefreshToken(raw) {
		return nil
	}
	rec, err := s.store.GetByHash(ctx, hashRefreshToken(raw))
	if errors.Is(err, errTokenNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get refresh token: %w", err)
	}
	if err := s.store.RevokeFamily(ctx, rec.FamilyID, s.now()); err != nil {
		return fmt.Errorf("revoke family: %w", err)
	}
	return nil
}

// RevokeAll ends every session of a user. Call it on "log out everywhere",
// password change, password reset, admin reset activation, and deactivation.
func (s *Sessions) RevokeAll(ctx context.Context, userID uuid.UUID) error {
	if err := s.store.RevokeAllForUser(ctx, userID, s.now()); err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}
	return nil
}

func (s *Sessions) pair(p Principal, refreshRaw string, refreshExp time.Time) (TokenPair, error) {
	access, accessExp, err := s.access.Issue(p)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      access,
		AccessExpiresAt:  accessExp,
		RefreshToken:     refreshRaw,
		RefreshExpiresAt: refreshExp,
	}, nil
}

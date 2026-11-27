package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrInvalidCredentials covers unknown student ID, wrong password, and
	// accounts not activated yet: one error so responses never reveal which.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrAccountInactive is returned only after the password was correct,
	// so it reveals nothing to someone who does not know the password.
	ErrAccountInactive = errors.New("auth: account is not active")
	// ErrBusy: no password-hashing slot freed up in time (login burst or attack).
	ErrBusy = errors.New("auth: password hashing busy")

	errUserNotFound = errors.New("auth: user not found")
)

const (
	maxStudentIDLen = 20
	// Upper bound on what we are willing to hash at login. Not the password
	// policy (that is checked when a password is set); just stops huge inputs.
	maxPasswordLen = 128
	// How long a login may wait for a free hashing slot. Only the hashing is
	// bounded, not the whole request, so a slow DB wake-up (Neon) is not cut off.
	hashWaitTimeout = 5 * time.Second
)

// UserSummary is the public view of the signed-in user, sent to the frontend.
type UserSummary struct {
	ID        uuid.UUID `json:"id"`
	StudentID string    `json:"student_id"`
	Name      string    `json:"name"`
	Nickname  string    `json:"nickname"`
	Role      Role      `json:"role"`
}

// loginUser is what login needs to know about an account.
type loginUser struct {
	Summary      UserSummary
	PasswordHash *string // nil until the account is activated
	Active       bool    // status == ACTIVE
}

type credentialStore interface {
	GetLoginUser(ctx context.Context, studentID string) (loginUser, error) // errUserNotFound if none
	GetUserSummary(ctx context.Context, id uuid.UUID) (UserSummary, error)
	UpdatePasswordHash(ctx context.Context, id uuid.UUID, hash string) error
}

type passwordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	Verify(ctx context.Context, password, encoded string) (bool, error)
	NeedsRehash(encoded string) bool
}

type sessionStarter interface {
	Start(ctx context.Context, p Principal) (TokenPair, error)
}

type LoginResult struct {
	Tokens TokenPair
	User   UserSummary
}

// Authenticator checks credentials and starts sessions.
type Authenticator struct {
	users     credentialStore
	hasher    passwordHasher
	sessions  sessionStarter
	logger    *slog.Logger
	dummyHash string
	hashWait  time.Duration
}

// NewAuthenticator hashes one random password at startup. That hash is
// verified whenever the account does not exist or has no password, so those
// requests take as long as a real one and timing cannot reveal valid student IDs.
func NewAuthenticator(ctx context.Context, users credentialStore, hasher passwordHasher, sessions sessionStarter, logger *slog.Logger) (*Authenticator, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("auth: random dummy password: %w", err)
	}
	dummy, err := hasher.Hash(ctx, base64.RawStdEncoding.EncodeToString(b))
	if err != nil {
		return nil, fmt.Errorf("auth: dummy hash: %w", err)
	}
	return &Authenticator{
		users: users, hasher: hasher, sessions: sessions, logger: logger,
		dummyHash: dummy, hashWait: hashWaitTimeout,
	}, nil
}

func (a *Authenticator) Login(ctx context.Context, studentID, password string) (LoginResult, error) {
	studentID = strings.TrimSpace(studentID)
	if studentID == "" || len(studentID) > maxStudentIDLen || password == "" || len(password) > maxPasswordLen {
		return LoginResult{}, ErrInvalidCredentials
	}

	u, err := a.users.GetLoginUser(ctx, studentID)
	if err != nil && !errors.Is(err, errUserNotFound) {
		return LoginResult{}, fmt.Errorf("get login user: %w", err)
	}

	if errors.Is(err, errUserNotFound) || u.PasswordHash == nil {
		// Burn the same time as a real check, then fail the same way.
		if _, err := a.verify(ctx, password, a.dummyHash); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{}, ErrInvalidCredentials
	}

	ok, err := a.verify(ctx, password, *u.PasswordHash)
	if err != nil {
		return LoginResult{}, err
	}
	if !ok {
		return LoginResult{}, ErrInvalidCredentials
	}

	if !u.Active {
		return LoginResult{}, ErrAccountInactive
	}

	// We have the plain password only now, so this is the moment to upgrade
	// an old hash. A failure here must not block the login.
	if a.hasher.NeedsRehash(*u.PasswordHash) {
		a.rehash(ctx, u.Summary.ID, password)
	}

	tokens, err := a.sessions.Start(ctx, Principal{UserID: u.Summary.ID, Role: u.Summary.Role})
	if err != nil {
		return LoginResult{}, fmt.Errorf("start session: %w", err)
	}
	return LoginResult{Tokens: tokens, User: u.Summary}, nil
}

// Me returns the profile of the signed-in user.
func (a *Authenticator) Me(ctx context.Context, id uuid.UUID) (UserSummary, error) {
	return a.users.GetUserSummary(ctx, id)
}

// verify runs the password check with a bounded wait for a hashing slot.
func (a *Authenticator) verify(ctx context.Context, password, encoded string) (bool, error) {
	hctx, cancel := context.WithTimeout(ctx, a.hashWait)
	defer cancel()

	ok, err := a.hasher.Verify(hctx, password, encoded)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return false, ErrBusy
	}
	if err != nil {
		return false, fmt.Errorf("verify password: %w", err)
	}
	return ok, nil
}

func (a *Authenticator) rehash(ctx context.Context, id uuid.UUID, password string) {
	newHash, err := a.hasher.Hash(ctx, password)
	if err == nil {
		err = a.users.UpdatePasswordHash(ctx, id, newHash)
	}
	if err != nil {
		a.logger.WarnContext(ctx, "password rehash failed", slog.String("user_id", id.String()), slog.String("err", err.Error()))
	}
}

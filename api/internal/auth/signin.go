package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	allowedGoogleDomain = "ku.th"
	maxStudentIDLen     = 20
	linkTicketTTL       = 10 * time.Minute
	linkTicketAudience  = "google-link"

	// Link attempts per Google account per hour. A real member needs one or
	// two tries (a typo); guessing other people's student IDs needs many.
	linkAttemptsPerHour = 10
)

var (
	// ErrNotKUAccount: not a verified Google Workspace account of ku.th.
	ErrNotKUAccount = errors.New("auth: not a verified @ku.th Google account")
	// ErrAccountInactive: the member is INACTIVE or ALUMNI.
	ErrAccountInactive = errors.New("auth: account is not active")
	// ErrLinkTicketInvalid: the link step expired, was tampered with, or never started.
	ErrLinkTicketInvalid = errors.New("auth: link ticket invalid or expired")
	// ErrStudentNotFound: no member has this student ID (not in the club list).
	ErrStudentNotFound = errors.New("auth: student ID not in the member list")
	// ErrStudentAlreadyLinked: this student ID is already linked to a Google account.
	ErrStudentAlreadyLinked = errors.New("auth: student ID already linked")
	// ErrGoogleAccountTaken: this Google account (or its email) is linked to another member.
	ErrGoogleAccountTaken = errors.New("auth: Google account already linked to another member")

	errUserNotFound = errors.New("auth: user not found")

	errLinkNoRows   = errors.New("auth: no linkable row updated")
	errLinkConflict = errors.New("auth: google_sub or email unique violation")
)

// TooManyAttemptsError: the Google account used up its link attempts for now.
type TooManyAttemptsError struct{ RetryAfter time.Duration }

func (e *TooManyAttemptsError) Error() string {
	return fmt.Sprintf("auth: too many link attempts, retry after %s", e.RetryAfter)
}

// UserSummary is the public view of the signed-in user, sent to the frontend.
type UserSummary struct {
	ID        uuid.UUID `json:"id"`
	StudentID string    `json:"student_id"`
	Name      string    `json:"name"`
	Nickname  string    `json:"nickname"`
	Role      Role      `json:"role"`
}

// LoginResult is a started session plus who it belongs to.
type LoginResult struct {
	Tokens TokenPair
	User   UserSummary
}

// signInUser is what sign-in needs to know about a member row.
type signInUser struct {
	Summary UserSummary
	Active  bool // status == ACTIVE
	Linked  bool // google_sub is set
}

type signInStore interface {
	GetUserByGoogleSub(ctx context.Context, sub string) (signInUser, error) // errUserNotFound if none
	GetUserByStudentID(ctx context.Context, studentID string) (signInUser, error)
	GetUserSummary(ctx context.Context, id uuid.UUID) (UserSummary, error)
	// LinkGoogleAccount sets google_sub + email only on an ACTIVE, not-yet-linked
	// row. errLinkNoRows if nothing matched, errLinkConflict on a unique violation.
	LinkGoogleAccount(ctx context.Context, studentID, sub, email string) error
}

// attemptLimiter is satisfied by ratelimit.Limiter.
type attemptLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error)
}

type sessionStarter interface {
	Start(ctx context.Context, p Principal) (TokenPair, error)
}

// SignInOutcome: exactly one of the two fields is set.
type SignInOutcome struct {
	Result     *LoginResult // signed in
	LinkTicket string       // first sign-in: the Google account must be linked to a student ID
}

// SignIn turns a verified Google identity into a session of our own.
//
//	known Google account  → session (Google only proves who you are; sessions are ours)
//	first sign-in         → link ticket → member types their student ID → linked + session
type SignIn struct {
	users    signInStore
	sessions sessionStarter
	limiter  attemptLimiter
	tickets  *linkTickets
	logger   *slog.Logger
}

func NewSignIn(users signInStore, sessions sessionStarter, limiter attemptLimiter, appSecret string, logger *slog.Logger) *SignIn {
	return &SignIn{users: users, sessions: sessions, limiter: limiter, tickets: newLinkTickets(appSecret), logger: logger}
}

// isKUIdentity requires all three: Google says the email is verified, the
// account belongs to the ku.th Workspace ("hd"), and the address ends in @ku.th.
// Checking only the email suffix is not enough: hd proves the account is
// managed by KU's Workspace, not just named like it.
func isKUIdentity(id GoogleIdentity) bool {
	return id.Subject != "" &&
		id.EmailVerified &&
		id.HostedDomain == allowedGoogleDomain &&
		strings.HasSuffix(strings.ToLower(id.Email), "@"+allowedGoogleDomain)
}

// Complete is called after Google sign-in succeeded and the ID token was verified.
func (s *SignIn) Complete(ctx context.Context, id GoogleIdentity) (SignInOutcome, error) {
	if !isKUIdentity(id) {
		return SignInOutcome{}, ErrNotKUAccount
	}

	u, err := s.users.GetUserByGoogleSub(ctx, id.Subject)
	if errors.Is(err, errUserNotFound) {
		ticket, err := s.tickets.issue(id)
		if err != nil {
			return SignInOutcome{}, err
		}
		return SignInOutcome{LinkTicket: ticket}, nil
	}
	if err != nil {
		return SignInOutcome{}, fmt.Errorf("get user by google sub: %w", err)
	}
	if !u.Active {
		return SignInOutcome{}, ErrAccountInactive
	}

	res, err := s.start(ctx, u.Summary)
	if err != nil {
		return SignInOutcome{}, err
	}
	return SignInOutcome{Result: &res}, nil
}

// Link attaches the Google account from the ticket to a member by student ID,
// then signs them in. Only rows that are ACTIVE and not yet linked can be claimed.
func (s *SignIn) Link(ctx context.Context, ticket, studentID string) (LoginResult, error) {
	id, err := s.tickets.verify(ticket)
	if err != nil {
		return LoginResult{}, ErrLinkTicketInvalid
	}

	// Limit per Google account, not per IP: the account is verified by Google
	// and cannot be faked, while the client IP behind Vercel + Render can be.
	allowed, retry, err := s.limiter.Allow(ctx, "link:"+id.Subject, linkAttemptsPerHour, time.Hour)
	switch {
	case err != nil:
		// Fail open: if Redis is down, members can still sign in. The SQL guard
		// (only unlinked rows) still applies; only the guessing limit is lost.
		s.logger.WarnContext(ctx, "link rate limiter unavailable, allowing attempt", slog.String("err", err.Error()))
	case !allowed:
		s.logger.WarnContext(ctx, "link attempts limited", slog.String("email", id.Email))
		return LoginResult{}, &TooManyAttemptsError{RetryAfter: retry}
	}

	studentID = strings.TrimSpace(studentID)
	if studentID == "" || len(studentID) > maxStudentIDLen {
		return LoginResult{}, ErrStudentNotFound
	}
	u, err := s.users.GetUserByStudentID(ctx, studentID)
	switch {
	case errors.Is(err, errUserNotFound):
		return LoginResult{}, ErrStudentNotFound
	case err != nil:
		return LoginResult{}, fmt.Errorf("get user by student id: %w", err)
	case !u.Active:
		return LoginResult{}, ErrAccountInactive
	case u.Linked:
		return LoginResult{}, ErrStudentAlreadyLinked
	}

	email := strings.ToLower(id.Email)
	switch err := s.users.LinkGoogleAccount(ctx, studentID, id.Subject, email); {
	case errors.Is(err, errLinkNoRows):
		return LoginResult{}, ErrStudentAlreadyLinked // linked or deactivated a moment ago
	case errors.Is(err, errLinkConflict):
		return LoginResult{}, ErrGoogleAccountTaken
	case err != nil:
		return LoginResult{}, fmt.Errorf("link google account: %w", err)
	}

	// Audit trail (replaces the old activation log): who claimed which student ID.
	s.logger.InfoContext(ctx, "google account linked",
		slog.String("user_id", u.Summary.ID.String()),
		slog.String("student_id", studentID),
		slog.String("email", email),
	)
	return s.start(ctx, u.Summary)
}

// Me returns the profile of the signed-in user.
func (s *SignIn) Me(ctx context.Context, id uuid.UUID) (UserSummary, error) {
	return s.users.GetUserSummary(ctx, id)
}

func (s *SignIn) start(ctx context.Context, u UserSummary) (LoginResult, error) {
	tokens, err := s.sessions.Start(ctx, Principal{UserID: u.ID, Role: u.Role})
	if err != nil {
		return LoginResult{}, fmt.Errorf("start session: %w", err)
	}
	return LoginResult{Tokens: tokens, User: u}, nil
}

// linkTickets are short-lived signed tokens (JWT) that carry a verified Google
// identity from the callback to the "type your student ID" step. Nothing is
// stored server-side: the signature proves we issued it. Replaying one is
// harmless because a Google account can be linked only once (unique google_sub).
type linkTickets struct {
	key []byte
	now func() time.Time
}

type linkClaims struct {
	Email string `json:"email"`
	jwt.RegisteredClaims
}

// newLinkTickets derives a key of its own from the app secret, so a link
// ticket can never pass as an access token, or the reverse.
func newLinkTickets(appSecret string) *linkTickets {
	m := hmac.New(sha256.New, []byte(appSecret))
	m.Write([]byte("ku-acoustic link-ticket v1"))
	return &linkTickets{key: m.Sum(nil), now: time.Now}
}

func (l *linkTickets) issue(id GoogleIdentity) (string, error) {
	now := l.now()
	claims := linkClaims{
		Email: id.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   id.Subject,
			Audience:  jwt.ClaimStrings{linkTicketAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(linkTicketTTL)),
		},
	}
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(l.key)
	if err != nil {
		return "", fmt.Errorf("auth: sign link ticket: %w", err)
	}
	return s, nil
}

func (l *linkTickets) verify(raw string) (GoogleIdentity, error) {
	var c linkClaims
	_, err := jwt.ParseWithClaims(raw, &c,
		func(*jwt.Token) (any, error) { return l.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(linkTicketAudience),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(l.now),
	)
	if err != nil || c.Subject == "" || c.Email == "" {
		return GoogleIdentity{}, ErrLinkTicketInvalid
	}
	return GoogleIdentity{Subject: c.Subject, Email: c.Email, EmailVerified: true, HostedDomain: allowedGoogleDomain}, nil
}

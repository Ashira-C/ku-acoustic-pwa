package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	mailer "github.com/Ashira-C/ku-acoustic-pwa/api/internal/mail"
)

var (
	ErrInvalidEmail     = errors.New("auth: email must be a valid @ku.th address")
	ErrAlreadyActivated = errors.New("auth: account is already activated")
	ErrEmailTaken       = errors.New("auth: email is already used by another account")

	errActivateNoRows = errors.New("auth: no activatable row updated")
	errEmailConflict  = errors.New("auth: email unique violation")
)

const (
	requiredEmailDomain = "@ku.th"
	maxEmailLen         = 254
	sendTimeout         = 30 * time.Second
)

var otpFormat = regexp.MustCompile(`^[0-9]{6}$`)

type activationStore interface {
	GetLoginUser(ctx context.Context, studentID string) (loginUser, error)
	GetUserSummary(ctx context.Context, id uuid.UUID) (UserSummary, error)
	EmailInUse(ctx context.Context, email string) (bool, error)
	// Activate sets email + password only while password_hash is NULL and the
	// account is ACTIVE. errActivateNoRows if nothing matched, errEmailConflict
	// if another account already has that email.
	Activate(ctx context.Context, id uuid.UUID, email, passwordHash string) error
}

type otpService interface {
	Issue(ctx context.Context, p otpPurpose, userID uuid.UUID, email string) (string, error)
	Verify(ctx context.Context, p otpPurpose, userID uuid.UUID, code string) (string, error)
	IssueTicket(ctx context.Context, p otpPurpose, userID uuid.UUID, email string) (string, error)
	PeekTicket(ctx context.Context, p otpPurpose, raw string) (uuid.UUID, string, error)
	RedeemTicket(ctx context.Context, p otpPurpose, raw string) (uuid.UUID, string, error)
}

// Activation is the first-time sign-in for members who were imported (or
// added by a manager) without a password:
//
//  1. Request:  student ID + @ku.th email  → a 6-digit code is emailed
//  2. Verify:   student ID + code          → a short-lived ticket
//  3. Complete: ticket + new password      → account activated and signed in
type Activation struct {
	users    activationStore
	otp      otpService
	hasher   passwordHasher
	sessions sessionStarter
	mail     mailer.Mailer
	logger   *slog.Logger
	hashWait time.Duration
	// runAsync sends email in the background; tests replace it to run inline.
	runAsync func(func())
}

func NewActivation(users activationStore, otp otpService, hasher passwordHasher, sessions sessionStarter, m mailer.Mailer, logger *slog.Logger) *Activation {
	return &Activation{
		users: users, otp: otp, hasher: hasher, sessions: sessions, mail: m, logger: logger,
		hashWait: hashWaitTimeout,
		runAsync: func(f func()) { go f() },
	}
}

// NormalizeKUEmail trims, lower-cases and checks the address is a plain @ku.th mailbox.
func NormalizeKUEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > maxEmailLen || !strings.HasSuffix(email, requiredEmailDomain) {
		return "", ErrInvalidEmail
	}
	addr, err := mail.ParseAddress(email)
	// ParseAddress also accepts `Name <x@ku.th>`; require the bare address.
	if err != nil || addr.Address != email || strings.Count(email, "@") != 1 {
		return "", ErrInvalidEmail
	}
	return email, nil
}

// Request always succeeds from the caller's point of view (except a malformed
// email), whether or not a code was sent. Unknown student IDs, accounts already
// activated, emails used by someone else, and rate limits all look the same,
// so this endpoint cannot be used to find out which accounts exist.
func (a *Activation) Request(ctx context.Context, studentID, rawEmail string) error {
	email, err := NormalizeKUEmail(rawEmail)
	if err != nil {
		return err
	}
	studentID = strings.TrimSpace(studentID)
	if studentID == "" || len(studentID) > maxStudentIDLen {
		return nil
	}

	u, ok, err := a.activatableUser(ctx, studentID)
	if err != nil || !ok {
		return err
	}

	inUse, err := a.users.EmailInUse(ctx, email)
	if err != nil {
		return fmt.Errorf("check email: %w", err)
	}
	if inUse {
		a.logger.InfoContext(ctx, "activation: email already in use, no code sent", slog.String("student_id", studentID))
		return nil
	}

	code, err := a.otp.Issue(ctx, purposeActivation, u.Summary.ID, email)
	if errors.Is(err, errOTPCooldown) || errors.Is(err, errOTPLimit) {
		a.logger.InfoContext(ctx, "activation: code rate-limited", slog.String("student_id", studentID), slog.String("reason", err.Error()))
		return nil
	}
	if err != nil {
		return fmt.Errorf("issue code: %w", err)
	}

	// Send in the background: the response time must not depend on whether an
	// email went out, or timing would reveal which student IDs exist.
	msg := mailer.Message{
		To:      email,
		Subject: "KU Acoustic: your activation code",
		Body: fmt.Sprintf("Your KU Acoustic activation code is %s.\n\n"+
			"It expires in %d minutes. If you did not request it, you can ignore this email.",
			code, int(otpTTL.Minutes())),
	}
	a.runAsync(func() {
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
		defer cancel()
		if err := a.mail.Send(sendCtx, msg); err != nil {
			a.logger.ErrorContext(sendCtx, "activation: sending code failed",
				slog.String("student_id", studentID), slog.String("err", err.Error()))
		}
	})
	return nil
}

// Verify exchanges a correct code for a ticket used in the final step.
func (a *Activation) Verify(ctx context.Context, studentID, code string) (string, error) {
	studentID = strings.TrimSpace(studentID)
	code = strings.TrimSpace(code)
	if !otpFormat.MatchString(code) || studentID == "" || len(studentID) > maxStudentIDLen {
		return "", ErrOTPInvalid
	}

	u, ok, err := a.activatableUser(ctx, studentID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrOTPInvalid
	}

	email, err := a.otp.Verify(ctx, purposeActivation, u.Summary.ID, code)
	if err != nil {
		return "", err
	}
	return a.otp.IssueTicket(ctx, purposeActivation, u.Summary.ID, email)
}

// Complete sets the password, saves the verified email and signs the user in.
func (a *Activation) Complete(ctx context.Context, ticket, password string) (LoginResult, error) {
	// Peek first: a weak password can be fixed and resubmitted with the same ticket.
	userID, _, err := a.otp.PeekTicket(ctx, purposeActivation, ticket)
	if err != nil {
		return LoginResult{}, err
	}
	user, err := a.users.GetUserSummary(ctx, userID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("get user: %w", err)
	}
	if err := ValidateNewPassword(password, user.StudentID); err != nil {
		return LoginResult{}, err
	}

	hash, err := a.hash(ctx, password)
	if err != nil {
		return LoginResult{}, err
	}

	// Now use the ticket up. If two requests race, only one gets past here.
	userID, email, err := a.otp.RedeemTicket(ctx, purposeActivation, ticket)
	if err != nil {
		return LoginResult{}, err
	}

	switch err := a.users.Activate(ctx, userID, email, hash); {
	case errors.Is(err, errActivateNoRows):
		return LoginResult{}, ErrAlreadyActivated
	case errors.Is(err, errEmailConflict):
		return LoginResult{}, ErrEmailTaken
	case err != nil:
		return LoginResult{}, fmt.Errorf("activate: %w", err)
	}

	// Audit trail agreed in Phase 0: who activated, when, with which email.
	a.logger.InfoContext(ctx, "account activated",
		slog.String("user_id", userID.String()),
		slog.String("student_id", user.StudentID),
		slog.String("email", email),
	)

	tokens, err := a.sessions.Start(ctx, Principal{UserID: userID, Role: user.Role})
	if err != nil {
		return LoginResult{}, fmt.Errorf("start session: %w", err)
	}
	return LoginResult{Tokens: tokens, User: user}, nil
}

// activatableUser: exists, ACTIVE, and has no password yet.
func (a *Activation) activatableUser(ctx context.Context, studentID string) (loginUser, bool, error) {
	u, err := a.users.GetLoginUser(ctx, studentID)
	if errors.Is(err, errUserNotFound) {
		return loginUser{}, false, nil
	}
	if err != nil {
		return loginUser{}, false, fmt.Errorf("get user: %w", err)
	}
	return u, u.Active && u.PasswordHash == nil, nil
}

func (a *Activation) hash(ctx context.Context, password string) (string, error) {
	hctx, cancel := context.WithTimeout(ctx, a.hashWait)
	defer cancel()
	h, err := a.hasher.Hash(hctx, password)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return "", ErrBusy
	}
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return h, nil
}

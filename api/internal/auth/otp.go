package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// otpPurpose keeps codes for different flows apart: an activation code
// can never be used to reset a password, and the reverse.
type otpPurpose string

const (
	purposeActivation otpPurpose = "activation"
	purposeReset      otpPurpose = "reset" // forgot password, next task
)

const (
	otpDigits      = 6
	otpTTL         = 10 * time.Minute // email can take a minute or two to arrive
	otpMaxAttempts = 5                // wrong guesses before the code is destroyed
	otpCooldown    = 60 * time.Second // minimum gap between two codes for one account
	otpMaxPerHour  = 5                // codes per account per hour
	ticketTTL      = 10 * time.Minute // time to choose a password after the code is accepted
)

var (
	// ErrOTPInvalid: wrong, expired, used up, or never issued. One error for all,
	// so a guesser learns nothing about which case it was.
	ErrOTPInvalid = errors.New("auth: invalid or expired code")
	// ErrTicketInvalid: the step-2 ticket is unknown, expired or already used.
	ErrTicketInvalid = errors.New("auth: invalid or expired ticket")

	errOTPCooldown = errors.New("auth: code requested too soon")
	errOTPLimit    = errors.New("auth: too many codes requested")
)

// verifyScript bumps the attempt counter atomically and refuses once it is
// past the limit, so parallel guesses cannot sneak past otpMaxAttempts.
// Returns {0} if no code exists, {-1} if over the limit (code deleted),
// otherwise {attempts, code_mac, email}.
var verifyScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then
  return {0}
end
local attempts = redis.call('HINCRBY', KEYS[1], 'attempts', 1)
if attempts > tonumber(ARGV[1]) then
  redis.call('DEL', KEYS[1])
  return {-1}
end
return {attempts, redis.call('HGET', KEYS[1], 'code_mac'), redis.call('HGET', KEYS[1], 'email')}
`)

// OTPStore keeps one-time codes and step-2 tickets in Redis. Nothing here
// needs to survive a restart: losing it only means asking for a new code.
type OTPStore struct {
	rdb    *redis.Client
	macKey []byte
}

// NewOTPStore derives its MAC key from the app secret, so stored codes are
// useless to someone who can read Redis but not the server's environment.
func NewOTPStore(rdb *redis.Client, appSecret string) *OTPStore {
	m := hmac.New(sha256.New, []byte(appSecret))
	m.Write([]byte("ku-acoustic otp v1"))
	return &OTPStore{rdb: rdb, macKey: m.Sum(nil)}
}

func otpKey(p otpPurpose, userID uuid.UUID) string { return fmt.Sprintf("otp:%s:%s", p, userID) }

// mac binds the code to the purpose and the user: the same digits for
// another user or flow produce a different value.
func (s *OTPStore) mac(p otpPurpose, userID uuid.UUID, code string) string {
	m := hmac.New(sha256.New, s.macKey)
	m.Write([]byte(string(p) + "|" + userID.String() + "|" + code))
	return hex.EncodeToString(m.Sum(nil))
}

// Issue creates a new code for (purpose, user), replacing any earlier one,
// and remembers which email it was sent to.
func (s *OTPStore) Issue(ctx context.Context, p otpPurpose, userID uuid.UUID, email string) (string, error) {
	key := otpKey(p, userID)

	ok, err := s.rdb.SetNX(ctx, key+":cooldown", 1, otpCooldown).Result()
	if err != nil {
		return "", fmt.Errorf("otp cooldown: %w", err)
	}
	if !ok {
		return "", errOTPCooldown
	}

	sent, err := s.rdb.Incr(ctx, key+":sent").Result()
	if err != nil {
		return "", fmt.Errorf("otp counter: %w", err)
	}
	if sent == 1 {
		if err := s.rdb.Expire(ctx, key+":sent", time.Hour).Err(); err != nil {
			return "", fmt.Errorf("otp counter expiry: %w", err)
		}
	}
	if sent > otpMaxPerHour {
		return "", errOTPLimit
	}

	code, err := randomDigits(otpDigits)
	if err != nil {
		return "", err
	}

	// MULTI/EXEC: the old code disappears and the new one appears together.
	_, err = s.rdb.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, key)
		pipe.HSet(ctx, key, "code_mac", s.mac(p, userID, code), "email", email, "attempts", 0)
		pipe.Expire(ctx, key, otpTTL)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("store otp: %w", err)
	}
	return code, nil
}

// Verify checks a code. On success the code is destroyed (single use) and
// the email it was sent to is returned.
func (s *OTPStore) Verify(ctx context.Context, p otpPurpose, userID uuid.UUID, code string) (string, error) {
	key := otpKey(p, userID)

	res, err := verifyScript.Run(ctx, s.rdb, []string{key}, otpMaxAttempts).Slice()
	if err != nil {
		return "", fmt.Errorf("verify otp: %w", err)
	}
	attempts, _ := res[0].(int64)
	if attempts <= 0 || len(res) != 3 {
		return "", ErrOTPInvalid
	}
	storedMAC, _ := res[1].(string)
	email, _ := res[2].(string)

	if !hmac.Equal([]byte(storedMAC), []byte(s.mac(p, userID, code))) {
		if attempts >= otpMaxAttempts {
			// Last allowed guess was wrong: destroy the code now.
			if err := s.rdb.Del(ctx, key).Err(); err != nil {
				return "", fmt.Errorf("delete exhausted otp: %w", err)
			}
		}
		return "", ErrOTPInvalid
	}

	// Two correct submissions at once: only the one that deletes the key wins.
	deleted, err := s.rdb.Del(ctx, key).Result()
	if err != nil {
		return "", fmt.Errorf("consume otp: %w", err)
	}
	if deleted == 0 {
		return "", ErrOTPInvalid
	}
	return email, nil
}

func ticketKey(p otpPurpose, raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("ticket:%s:%s", p, hex.EncodeToString(sum[:]))
}

// IssueTicket is handed out after a correct code. It proves "this browser
// passed the OTP step" for the final step (choosing a password).
func (s *OTPStore) IssueTicket(ctx context.Context, p otpPurpose, userID uuid.UUID, email string) (string, error) {
	raw, _, err := newRefreshToken() // same format: 32 random bytes, base64url
	if err != nil {
		return "", err
	}
	if err := s.rdb.Set(ctx, ticketKey(p, raw), userID.String()+"|"+email, ticketTTL).Err(); err != nil {
		return "", fmt.Errorf("store ticket: %w", err)
	}
	return raw, nil
}

// PeekTicket reads a ticket without using it up, so a weak password can be
// rejected and retried without repeating the OTP step.
func (s *OTPStore) PeekTicket(ctx context.Context, p otpPurpose, raw string) (uuid.UUID, string, error) {
	return s.readTicket(ctx, p, raw, false)
}

// RedeemTicket reads and deletes a ticket in one step (GETDEL), so it works once.
func (s *OTPStore) RedeemTicket(ctx context.Context, p otpPurpose, raw string) (uuid.UUID, string, error) {
	return s.readTicket(ctx, p, raw, true)
}

func (s *OTPStore) readTicket(ctx context.Context, p otpPurpose, raw string, consume bool) (uuid.UUID, string, error) {
	if !wellFormedRefreshToken(raw) {
		return uuid.Nil, "", ErrTicketInvalid
	}
	var (
		val string
		err error
	)
	if consume {
		val, err = s.rdb.GetDel(ctx, ticketKey(p, raw)).Result()
	} else {
		val, err = s.rdb.Get(ctx, ticketKey(p, raw)).Result()
	}
	if errors.Is(err, redis.Nil) {
		return uuid.Nil, "", ErrTicketInvalid
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("read ticket: %w", err)
	}

	idPart, email, found := strings.Cut(val, "|")
	userID, perr := uuid.Parse(idPart)
	if !found || perr != nil {
		return uuid.Nil, "", fmt.Errorf("corrupt ticket value")
	}
	return userID, email, nil
}

// randomDigits returns n uniformly random digits from crypto/rand.
func randomDigits(n int) (string, error) {
	var b strings.Builder
	for i := 0; i < n; i++ {
		d, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", fmt.Errorf("random digit: %w", err)
		}
		b.WriteByte(byte('0' + d.Int64()))
	}
	return b.String(), nil
}

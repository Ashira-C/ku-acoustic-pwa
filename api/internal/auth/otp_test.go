package auth

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestOTPStore runs an in-memory Redis (miniredis) so tests need no server.
func newTestOTPStore(t *testing.T) (*OTPStore, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewOTPStore(rdb, testSecret), mr
}

func TestOTPIssueAndVerify(t *testing.T) {
	s, mr := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()

	code, err := s.Issue(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)
	assert.Regexp(t, `^[0-9]{6}$`, code)

	// The code itself is never stored, only its MAC.
	stored := mr.HGet(otpKey(purposeActivation, user), "code_mac")
	assert.NotContains(t, stored, code)

	email, err := s.Verify(ctx, purposeActivation, user, code)
	require.NoError(t, err)
	assert.Equal(t, "a@ku.th", email)

	// Single use.
	_, err = s.Verify(ctx, purposeActivation, user, code)
	assert.ErrorIs(t, err, ErrOTPInvalid)
}

func TestOTPIsBoundToPurposeAndUser(t *testing.T) {
	s, _ := newTestOTPStore(t)
	ctx := context.Background()
	alice, bob := uuid.New(), uuid.New()

	code, err := s.Issue(ctx, purposeActivation, alice, "a@ku.th")
	require.NoError(t, err)

	_, err = s.Verify(ctx, purposeReset, alice, code)
	assert.ErrorIs(t, err, ErrOTPInvalid, "activation code must not reset a password")
	_, err = s.Verify(ctx, purposeActivation, bob, code)
	assert.ErrorIs(t, err, ErrOTPInvalid, "another user's code must not work")
}

func TestOTPExpires(t *testing.T) {
	s, mr := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()
	code, err := s.Issue(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)

	mr.FastForward(otpTTL + time.Second)
	_, err = s.Verify(ctx, purposeActivation, user, code)
	assert.ErrorIs(t, err, ErrOTPInvalid)
}

func TestOTPWrongGuessesDestroyCode(t *testing.T) {
	s, _ := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()
	code, err := s.Issue(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)

	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 0; i < otpMaxAttempts; i++ {
		_, err := s.Verify(ctx, purposeActivation, user, wrong)
		assert.ErrorIs(t, err, ErrOTPInvalid)
	}
	// After 5 wrong guesses even the right code is refused.
	_, err = s.Verify(ctx, purposeActivation, user, code)
	assert.ErrorIs(t, err, ErrOTPInvalid)
}

func TestOTPParallelGuessesCannotExceedLimit(t *testing.T) {
	s, _ := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()
	code, err := s.Issue(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)

	// 50 wrong guesses at once, then the right code: it must already be gone.
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			guess := strings.Repeat(string(rune('0'+i%10)), 6)
			if guess != code {
				_, _ = s.Verify(ctx, purposeActivation, user, guess)
			}
		}(i)
	}
	wg.Wait()

	_, err = s.Verify(ctx, purposeActivation, user, code)
	assert.ErrorIs(t, err, ErrOTPInvalid)
}

func TestOTPCooldownAndHourlyLimit(t *testing.T) {
	s, mr := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()

	_, err := s.Issue(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)
	_, err = s.Issue(ctx, purposeActivation, user, "a@ku.th")
	assert.ErrorIs(t, err, errOTPCooldown, "second code within 60 s")

	for i := 2; i <= otpMaxPerHour; i++ {
		mr.FastForward(otpCooldown)
		_, err = s.Issue(ctx, purposeActivation, user, "a@ku.th")
		require.NoError(t, err, "code %d", i)
	}
	mr.FastForward(otpCooldown)
	_, err = s.Issue(ctx, purposeActivation, user, "a@ku.th")
	assert.ErrorIs(t, err, errOTPLimit, "sixth code within the hour")

	mr.FastForward(time.Hour)
	_, err = s.Issue(ctx, purposeActivation, user, "a@ku.th")
	assert.NoError(t, err, "allowed again after an hour")
}

func TestOTPNewCodeReplacesOld(t *testing.T) {
	s, mr := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()
	first, err := s.Issue(ctx, purposeActivation, user, "old@ku.th")
	require.NoError(t, err)
	mr.FastForward(otpCooldown)
	second, err := s.Issue(ctx, purposeActivation, user, "new@ku.th")
	require.NoError(t, err)

	if first != second {
		_, err = s.Verify(ctx, purposeActivation, user, first)
		assert.ErrorIs(t, err, ErrOTPInvalid)
	}
	email, err := s.Verify(ctx, purposeActivation, user, second)
	require.NoError(t, err)
	assert.Equal(t, "new@ku.th", email, "the code proves the email it was sent to")
}

func TestTicketPeekAndRedeem(t *testing.T) {
	s, mr := newTestOTPStore(t)
	ctx := context.Background()
	user := uuid.New()

	ticket, err := s.IssueTicket(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)

	id, email, err := s.PeekTicket(ctx, purposeActivation, ticket)
	require.NoError(t, err)
	assert.Equal(t, user, id)
	assert.Equal(t, "a@ku.th", email)

	_, _, err = s.RedeemTicket(ctx, purposeActivation, ticket)
	require.NoError(t, err)
	_, _, err = s.RedeemTicket(ctx, purposeActivation, ticket)
	assert.ErrorIs(t, err, ErrTicketInvalid, "a ticket works once")

	other, err := s.IssueTicket(ctx, purposeActivation, user, "a@ku.th")
	require.NoError(t, err)
	_, _, err = s.RedeemTicket(ctx, purposeReset, other)
	assert.ErrorIs(t, err, ErrTicketInvalid, "bound to its purpose")

	mr.FastForward(ticketTTL + time.Second)
	_, _, err = s.PeekTicket(ctx, purposeActivation, other)
	assert.ErrorIs(t, err, ErrTicketInvalid, "expires")

	_, _, err = s.PeekTicket(ctx, purposeActivation, "junk")
	assert.ErrorIs(t, err, ErrTicketInvalid)
}

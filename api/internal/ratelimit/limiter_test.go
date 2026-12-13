package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestLimiter runs an in-memory Redis (miniredis), so no server is needed.
func newTestLimiter(t *testing.T) (*Limiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return New(rdb), mr
}

func TestAllowUpToLimitThenBlock(t *testing.T) {
	l, _ := newTestLimiter(t)
	ctx := context.Background()

	for i := 1; i <= 3; i++ {
		ok, _, err := l.Allow(ctx, "k", 3, time.Hour)
		require.NoError(t, err)
		assert.True(t, ok, "attempt %d", i)
	}

	ok, retry, err := l.Allow(ctx, "k", 3, time.Hour)
	require.NoError(t, err)
	assert.False(t, ok, "4th attempt is blocked")
	assert.InDelta(t, time.Hour.Seconds(), retry.Seconds(), 1, "retry after the rest of the window")
}

func TestWindowResets(t *testing.T) {
	l, mr := newTestLimiter(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _, _ = l.Allow(ctx, "k", 2, time.Minute)
	}

	mr.FastForward(time.Minute + time.Second)
	ok, _, err := l.Allow(ctx, "k", 2, time.Minute)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestWindowDoesNotSlide(t *testing.T) {
	l, mr := newTestLimiter(t)
	ctx := context.Background()

	_, _, _ = l.Allow(ctx, "k", 5, time.Minute)
	mr.FastForward(50 * time.Second)
	_, _, _ = l.Allow(ctx, "k", 5, time.Minute) // must not push the expiry back

	assert.InDelta(t, 10, mr.TTL("ratelimit:k").Seconds(), 1, "expiry is fixed by the first attempt")
}

func TestKeysAreIndependent(t *testing.T) {
	l, _ := newTestLimiter(t)
	ctx := context.Background()
	_, _, _ = l.Allow(ctx, "a", 1, time.Hour)
	ok, _, _ := l.Allow(ctx, "a", 1, time.Hour)
	assert.False(t, ok)

	ok, _, err := l.Allow(ctx, "b", 1, time.Hour)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestRedisDown(t *testing.T) {
	l, mr := newTestLimiter(t)
	mr.Close()

	_, _, err := l.Allow(context.Background(), "k", 1, time.Hour)
	assert.Error(t, err, "the caller decides what to do when Redis is unreachable")
}

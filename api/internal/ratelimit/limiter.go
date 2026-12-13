// Package ratelimit counts attempts per key in Redis (fixed window).
package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limiter allows at most `limit` attempts per key per window. Counters live in
// Redis, so they are shared by every server instance and expire on their own.
type Limiter struct {
	rdb    *redis.Client
	prefix string
}

func New(rdb *redis.Client) *Limiter {
	return &Limiter{rdb: rdb, prefix: "ratelimit:"}
}

// Allow counts one attempt for key. It returns false once the key has used up
// its limit in the current window, together with how long until the window
// resets. An error means Redis could not be reached; the caller decides
// whether to fail open or closed.
func (l *Limiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	k := l.prefix + key

	// MULTI/EXEC: the increment and the expiry happen together. EXPIRE NX only
	// sets the expiry on the first attempt, so the window does not slide
	// forward with every new attempt, and a key can never be left without one.
	var incr *redis.IntCmd
	var ttl *redis.DurationCmd
	_, err := l.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, k)
		p.ExpireNX(ctx, k, window)
		ttl = p.PTTL(ctx, k)
		return nil
	})
	if err != nil {
		return false, 0, fmt.Errorf("ratelimit: %w", err)
	}

	if incr.Val() > int64(limit) {
		retry := ttl.Val()
		if retry <= 0 {
			retry = window
		}
		return false, retry, nil
	}
	return true, 0, nil
}

package ratelimiter

import (
	"sync"
	"time"
)

type Bucket struct {
	tokens     float64
	lastRefill time.Time
}

// RateLimiter is a token-bucket limiter with an independent bucket per
// key, so one client exhausting its allowance never starves the others.
type RateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*Bucket
	rate    float64 // tokens per second: limit/duration
	cap     float64 // bucket capacity: limit

	// A bucket untouched for a whole window has refilled completely and is
	// indistinguishable from a new one, so it can be dropped. Sweeping at
	// most once per window keeps the cost amortised across requests.
	window    time.Duration
	lastSweep time.Time
}

func NewRateLimiter(limit int, duration time.Duration) *RateLimiter {
	if duration <= 0 {
		duration = time.Second
	}
	return &RateLimiter{
		buckets: make(map[string]*Bucket),
		rate:    float64(limit) / duration.Seconds(),
		cap:     float64(limit),

		window:    duration,
		lastSweep: time.Now(),
	}
}

// Allow reports whether one request for key may proceed right now. A key
// seen for the first time starts with a full bucket.
func (rl *RateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	if now.Sub(rl.lastSweep) >= rl.window {
		rl.evictIdle(now)
	}

	bucket, ok := rl.buckets[key]
	if !ok {
		bucket = &Bucket{tokens: rl.cap, lastRefill: now}
		rl.buckets[key] = bucket
	}

	// refill tokens
	elapsed := now.Sub(bucket.lastRefill).Seconds()
	bucket.tokens += elapsed * rl.rate
	if bucket.tokens > rl.cap {
		bucket.tokens = rl.cap
	}
	bucket.lastRefill = now

	// check availability
	if bucket.tokens >= 1 {
		bucket.tokens--
		return true
	}
	return false
}

// evictIdle drops every bucket that has been idle for a full window. The
// caller holds rl.mu.
func (rl *RateLimiter) evictIdle(now time.Time) {
	for key, bucket := range rl.buckets {
		if now.Sub(bucket.lastRefill) >= rl.window {
			delete(rl.buckets, key)
		}
	}
	rl.lastSweep = now
}

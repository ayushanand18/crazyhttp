package ratelimiter

import (
	"testing"
	"time"
)

func TestAllow_EnforcesLimitPerKey(t *testing.T) {
	rl := NewRateLimiter(2, time.Minute)

	if !rl.Allow("a") || !rl.Allow("a") {
		t.Fatal("first two requests for key a must pass")
	}
	if rl.Allow("a") {
		t.Fatal("third request for key a must be rejected")
	}
	// A different key has its own full bucket.
	if !rl.Allow("b") || !rl.Allow("b") {
		t.Fatal("key b must not be affected by key a's usage")
	}
	if rl.Allow("b") {
		t.Fatal("third request for key b must be rejected")
	}
}

func TestAllow_RefillsOverTime(t *testing.T) {
	rl := NewRateLimiter(1, 100*time.Millisecond)

	if !rl.Allow("a") {
		t.Fatal("first request must pass")
	}
	if rl.Allow("a") {
		t.Fatal("immediate second request must be rejected")
	}

	// Wait for more than one token period, then expect success again.
	time.Sleep(150 * time.Millisecond)
	if !rl.Allow("a") {
		t.Fatal("request after refill window must pass")
	}
}

func TestAllow_EvictsBucketsIdleForAWindow(t *testing.T) {
	rl := NewRateLimiter(1, 50*time.Millisecond)

	rl.Allow("idle-1")
	rl.Allow("idle-2")
	time.Sleep(70 * time.Millisecond)
	rl.Allow("active")

	rl.mu.Lock()
	defer rl.mu.Unlock()
	if _, kept := rl.buckets["active"]; !kept || len(rl.buckets) != 1 {
		t.Fatalf("expected only the active bucket to remain, have %d", len(rl.buckets))
	}
}

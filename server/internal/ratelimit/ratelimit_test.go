package ratelimit

import (
	"testing"
	"time"

	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
)

func TestRefillAndFailureBackoffUseInjectedClock(t *testing.T) {
	now := time.Unix(1700000000, 0)
	limiter := New(clock.Func(func() time.Time { return now }))
	policy := config.Bucket{Count: 2, Seconds: 10}
	key := Key{"test", "peer"}
	if limiter.Allow(key, policy) != 0 || limiter.Allow(key, policy) != 0 || limiter.Allow(key, policy) != 5 {
		t.Fatal("token bucket did not limit at capacity")
	}
	now = now.Add(5 * time.Second)
	if limiter.Allow(key, policy) != 0 {
		t.Fatal("token bucket did not refill")
	}
	if limiter.RecordFailure(key, policy) != 0 || limiter.RecordFailure(key, policy) != 1 || limiter.Blocked(key) != 1 {
		t.Fatal("failure limit did not start backoff")
	}
	now = now.Add(time.Second)
	if limiter.Blocked(key) != 0 || limiter.RecordFailure(key, policy) != 2 {
		t.Fatal("repeated failure did not double backoff")
	}
	limiter.ClearFailures(key)
	if limiter.Blocked(key) != 0 {
		t.Fatal("successful authentication did not reset failure history")
	}
}

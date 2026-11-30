package ratelimit

import (
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
)

type Key struct {
	Scope string
	Value string
}

type Limiter struct {
	clock    clock.Clock
	mu       sync.Mutex
	buckets  map[Key]bucket
	failures map[Key]failure
	nextTrim time.Time
}

type bucket struct {
	policy config.Bucket
	limit  *rate.Limiter
	seen   time.Time
}

type failure struct {
	count    int
	resetAt  time.Time
	blocked  time.Time
	lastWait time.Duration
}

func New(c clock.Clock) *Limiter {
	return &Limiter{clock: c, buckets: make(map[Key]bucket), failures: make(map[Key]failure)}
}

// Allow returns zero when a request was admitted, otherwise the wait rounded up to seconds.
func (l *Limiter) Allow(key Key, policy config.Bucket) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	l.trim(now)
	limit := l.bucketAt(key, policy, now)
	if limit.AllowN(now, 1) {
		return 0
	}
	return waitForToken(limit, now)
}

// AllowPair charges distinct identity buckets together after both admit the request.
func (l *Limiter) AllowPair(first, second Key, policy config.Bucket) int {
	if first == second {
		return l.Allow(first, policy)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	l.trim(now)
	one, two := l.bucketAt(first, policy, now), l.bucketAt(second, policy, now)
	if wait := max(waitForToken(one, now), waitForToken(two, now)); wait > 0 {
		return wait
	}
	one.AllowN(now, 1)
	two.AllowN(now, 1)
	return 0
}

func (l *Limiter) bucketAt(key Key, policy config.Bucket, now time.Time) *rate.Limiter {
	entry := l.buckets[key]
	if entry.limit == nil || entry.policy != policy {
		entry.policy = policy
		entry.limit = rate.NewLimiter(rate.Limit(float64(policy.Count)/float64(policy.Seconds)), policy.Count)
	}
	entry.seen = now
	l.buckets[key] = entry
	return entry.limit
}

func waitForToken(limit *rate.Limiter, now time.Time) int {
	tokens := limit.TokensAt(now)
	if tokens >= 1 {
		return 0
	}
	seconds := (1 - tokens) / float64(limit.Limit())
	return max(1, int(math.Ceil(seconds)))
}

func (l *Limiter) Blocked(key Key) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return waitSeconds(l.failures[key].blocked.Sub(l.clock.Now()))
}

func (l *Limiter) FailureState(key Key) (failed bool, retryAfter int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	entry := l.failures[key]
	return entry.count > 0 && now.Before(entry.resetAt), waitSeconds(entry.blocked.Sub(now))
}

func (l *Limiter) RecordFailure(key Key, policy config.Bucket) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	l.trim(now)
	entry := l.failures[key]
	if !now.Before(entry.resetAt) && !now.Before(entry.blocked) {
		entry = failure{resetAt: now.Add(policy.Window())}
	}
	entry.count++
	if entry.count >= policy.Count {
		if entry.lastWait == 0 {
			entry.lastWait = time.Second
		} else {
			entry.lastWait = min(2*entry.lastWait, 15*time.Minute)
		}
		entry.blocked = now.Add(entry.lastWait)
		entry.resetAt = entry.blocked.Add(policy.Window())
	}
	l.failures[key] = entry
	return waitSeconds(entry.blocked.Sub(now))
}

func (l *Limiter) ClearFailures(key Key) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

func (l *Limiter) trim(now time.Time) {
	if now.Before(l.nextTrim) {
		return
	}
	l.nextTrim = now.Add(time.Minute)
	for key, entry := range l.buckets {
		if now.Sub(entry.seen) >= entry.policy.Window() {
			delete(l.buckets, key)
		}
	}
	for key, entry := range l.failures {
		if !now.Before(entry.resetAt) {
			delete(l.failures, key)
		}
	}
}

func waitSeconds(duration time.Duration) int {
	if duration <= 0 {
		return 0
	}
	return int((duration-1)/time.Second) + 1
}

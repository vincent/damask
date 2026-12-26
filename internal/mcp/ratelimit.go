package mcp

import (
	"strconv"
	"sync"
	"time"
)

// rateLimiter is a fixed-window request counter keyed by credential.
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	buckets map[string]*bucket
	lastGC  time.Time
}

type bucket struct {
	start time.Time
	count int
}

func newRateLimiter(limit int, window time.Duration, now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{limit: limit, window: window, now: now, buckets: map[string]*bucket{}}
}

// allow records a request for key. When the budget is exhausted it returns
// false and the number of seconds until the window resets.
func (l *rateLimiter) allow(key string) (ok bool, retryAfterSec int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.gc(now)

	b := l.buckets[key]
	if b == nil || now.Sub(b.start) >= l.window {
		b = &bucket{start: now}
		l.buckets[key] = b
	}
	if b.count >= l.limit {
		retry := int(b.start.Add(l.window).Sub(now).Seconds()) + 1
		return false, max(retry, 1)
	}
	b.count++
	return true, 0
}

// gc drops expired buckets at most once per window.
func (l *rateLimiter) gc(now time.Time) {
	if now.Sub(l.lastGC) < l.window {
		return
	}
	l.lastGC = now
	for k, b := range l.buckets {
		if now.Sub(b.start) >= l.window {
			delete(l.buckets, k)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

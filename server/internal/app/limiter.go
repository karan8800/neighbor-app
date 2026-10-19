package app

import (
	"sync"
	"time"
)

// limiter is an in-memory token bucket per key (IP, user, phone).
// With several API instances each enforces its own budget; move it to Redis
// when you run many instances and need one shared budget.
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter() *limiter {
	l := &limiter{buckets: map[string]*bucket{}}
	go func() {
		for range time.Tick(5 * time.Minute) {
			l.mu.Lock()
			cut := time.Now().Add(-30 * time.Minute)
			for k, b := range l.buckets {
				if b.last.Before(cut) {
					delete(l.buckets, k)
				}
			}
			l.mu.Unlock()
		}
	}()
	return l
}

// allow spends one token from key's bucket, which holds up to burst tokens and refills at perMin per minute.
func (l *limiter) allow(key string, burst, perMin float64) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: burst, last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Minutes() * perMin
	if b.tokens > burst {
		b.tokens = burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

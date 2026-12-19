package api

import (
	"sync"
	"time"
)

const (
	loginUserThreshold = 5
	loginBaseBlock     = time.Second
	loginMaxBlock      = time.Minute
	loginIdleTTL       = 15 * time.Minute
	loginMaxKeys       = 10000
	loginMaxConcurrent = 2
)

type failures struct {
	count int
	until time.Time
}

type limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	maxKeys int
	m       map[string]failures
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, maxKeys: loginMaxKeys, m: make(map[string]failures)}
}

func (l *limiter) retryAfter(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return max(0, l.m[key].until.Sub(l.now()))
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f, ok := l.m[key]
	if !ok && len(l.m) >= l.maxKeys {
		l.evict(now)
	}
	if !now.Before(f.until.Add(loginIdleTTL)) {
		f.count = 0
	}
	f.count++
	f.until = now
	if f.count >= loginUserThreshold {
		// Cap the shift before multiplying a duration.
		delay := loginBaseBlock << min(f.count-loginUserThreshold, 30)
		f.until = now.Add(min(delay, loginMaxBlock))
	}
	l.m[key] = f
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

func (l *limiter) evict(now time.Time) {
	var oldest string
	for k, f := range l.m {
		if !now.Before(f.until.Add(loginIdleTTL)) {
			delete(l.m, k)
		} else if oldest == "" || f.until.Before(l.m[oldest].until) {
			oldest = k
		}
	}
	if len(l.m) >= l.maxKeys {
		delete(l.m, oldest)
	}
}

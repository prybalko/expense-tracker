package api

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter() (*limiter, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newLimiter(clock.now), clock
}

func failN(l *limiter, key string, n int) {
	for range n {
		l.fail(key)
	}
}

func TestLimiterThreshold(t *testing.T) {
	l, _ := newTestLimiter()
	failN(l, "k", loginUserThreshold-1)
	if wait := l.retryAfter("k"); wait != 0 {
		t.Fatalf("below threshold: got %v want 0", wait)
	}
	l.fail("k")
	if wait := l.retryAfter("k"); wait != loginBaseBlock {
		t.Fatalf("at threshold: got %v want %v", wait, loginBaseBlock)
	}
	if wait := l.retryAfter("other"); wait != 0 {
		t.Fatalf("other key: got %v want 0", wait)
	}
}

func TestLimiterBackoffGrowthAndCap(t *testing.T) {
	l, clock := newTestLimiter()
	failN(l, "k", loginUserThreshold-1)
	want := loginBaseBlock
	for i := range 100 {
		l.fail("k")
		wait := l.retryAfter("k")
		if wait != want {
			t.Fatalf("step %d: got %v want %v", i, wait, want)
		}
		clock.advance(wait)
		want = min(want*2, loginMaxBlock)
	}
	if want != loginMaxBlock {
		t.Fatalf("cap not reached: %v", want)
	}
}

func TestLimiterReset(t *testing.T) {
	l, _ := newTestLimiter()
	failN(l, "k", loginUserThreshold)
	l.reset("k")
	if wait := l.retryAfter("k"); wait != 0 {
		t.Fatalf("after reset: got %v want 0", wait)
	}
	failN(l, "k", loginUserThreshold-1)
	if wait := l.retryAfter("k"); wait != 0 {
		t.Fatalf("counter not reset: got %v want 0", wait)
	}
}

func TestLimiterExpiry(t *testing.T) {
	l, clock := newTestLimiter()
	failN(l, "k", loginUserThreshold)
	clock.advance(loginBaseBlock + loginIdleTTL)
	failN(l, "k", loginUserThreshold-1)
	if wait := l.retryAfter("k"); wait != 0 {
		t.Fatalf("failure after expiry: got %v want 0", wait)
	}
}

func TestLimiterMaxKeys(t *testing.T) {
	l, clock := newTestLimiter()
	l.maxKeys = 3
	for _, k := range []string{"a", "b", "c", "d"} {
		l.fail(k)
		clock.advance(time.Second)
	}
	if len(l.m) != 3 {
		t.Fatalf("entries: got %d want 3", len(l.m))
	}
	if _, ok := l.m["a"]; ok {
		t.Fatal("oldest entry not evicted")
	}
}

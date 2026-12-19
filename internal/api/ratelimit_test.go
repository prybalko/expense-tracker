package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter() (*limiter, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newLimiter(loginUserThreshold, clock.now), clock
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

func TestClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies("10.0.0.0/8, 172.18.0.0/16")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	tests := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"trusted proxy uses rightmost xff", "172.18.0.2:5000", []string{"1.1.1.1, 203.0.113.7"}, "203.0.113.7"},
		{"trusted proxy uses last xff header", "10.1.2.3:5000", []string{"1.1.1.1", "203.0.113.7"}, "203.0.113.7"},
		{"proxy chain", "10.1.2.3:5000", []string{"1.1.1.1, 203.0.113.7, 172.18.0.2"}, "203.0.113.7"},
		{"chain across headers", "10.1.2.3:5000", []string{"2001:db8::1", "172.18.0.2"}, "2001:db8::1"},
		{"invalid middle hop", "10.1.2.3:5000", []string{"1.1.1.1, invalid, 172.18.0.2"}, "172.18.0.2"},
		{"zone rejected", "10.1.2.3:5000", []string{"fe80::1%eth0"}, "10.1.2.3"},
		{"trusted proxy without xff", "10.1.2.3:5000", nil, "10.1.2.3"},
		{"untrusted peer ignores xff", "198.51.100.9:5000", []string{"203.0.113.7"}, "198.51.100.9"},
		{"malformed xff falls back", "10.1.2.3:5000", []string{"203.0.113.7, not-an-ip"}, "10.1.2.3"},
		{"empty xff entry falls back", "10.1.2.3:5000", []string{"203.0.113.7,"}, "10.1.2.3"},
		{"ipv4-mapped peer is trusted", "[::ffff:10.1.2.3]:5000", []string{"203.0.113.7"}, "203.0.113.7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", http.NoBody)
			req.RemoteAddr = tc.remote
			for _, v := range tc.xff {
				req.Header.Add("X-Forwarded-For", v)
			}
			if got := clientIP(req, trusted); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestParseTrustedProxies(t *testing.T) {
	got, err := ParseTrustedProxies("")
	if err != nil || len(got) != 0 {
		t.Fatalf("empty: got %v, %v", got, err)
	}
	got, err = ParseTrustedProxies("172.18.0.0/16,fd00::/8")
	if err != nil || len(got) != 2 || got[0] != netip.MustParsePrefix("172.18.0.0/16") {
		t.Fatalf("valid: got %v, %v", got, err)
	}
	if _, err := ParseTrustedProxies("172.18.0.0/16,bogus"); err == nil {
		t.Fatal("invalid CIDR accepted")
	}
}

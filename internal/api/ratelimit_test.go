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

func newTestLimiter() (*loginLimiter, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newLoginLimiter(clock.now), clock
}

func TestLimiterThreshold(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 1; i < loginUserThreshold; i++ {
		if block := l.fail("k", loginUserThreshold); block != 0 {
			t.Fatalf("failure %d: got block %v want 0", i, block)
		}
		if wait := l.retryAfter("k"); wait != 0 {
			t.Fatalf("failure %d: got retryAfter %v want 0", i, wait)
		}
	}
	if block := l.fail("k", loginUserThreshold); block != loginBaseBlock {
		t.Fatalf("threshold failure: got block %v want %v", block, loginBaseBlock)
	}
	if wait := l.retryAfter("other", "k"); wait != loginBaseBlock {
		t.Fatalf("retryAfter: got %v want %v", wait, loginBaseBlock)
	}
}

func TestLimiterBackoffGrowthAndCap(t *testing.T) {
	l, clock := newTestLimiter()
	for range loginUserThreshold - 1 {
		l.fail("k", loginUserThreshold)
	}
	want := loginBaseBlock
	for i := range 100 {
		block := l.fail("k", loginUserThreshold)
		if block != want {
			t.Fatalf("step %d: got block %v want %v", i, block, want)
		}
		clock.advance(block)
		if wait := l.retryAfter("k"); wait != 0 {
			t.Fatalf("step %d: still blocked %v after block ended", i, wait)
		}
		want = min(want*2, loginMaxBlock)
	}
	if want != loginMaxBlock {
		t.Fatalf("cap not reached: %v", want)
	}
}

func TestLimiterReset(t *testing.T) {
	l, _ := newTestLimiter()
	for range loginUserThreshold {
		l.fail("k", loginUserThreshold)
	}
	l.reset("k")
	if wait := l.retryAfter("k"); wait != 0 {
		t.Fatalf("after reset: got %v want 0", wait)
	}
	if block := l.fail("k", loginUserThreshold); block != 0 {
		t.Fatalf("first failure after reset: got block %v want 0", block)
	}
}

func TestLimiterExpiry(t *testing.T) {
	l, clock := newTestLimiter()
	for range loginUserThreshold {
		l.fail("k", loginUserThreshold)
	}
	clock.advance(loginBaseBlock + loginIdleTTL)
	l.retryAfter("k")
	if _, ok := l.entries["k"]; ok {
		t.Fatal("entry not expired")
	}
	if block := l.fail("k", loginUserThreshold); block != 0 {
		t.Fatalf("failure after expiry: got block %v want 0", block)
	}
}

func TestLimiterMaxKeys(t *testing.T) {
	l, clock := newTestLimiter()
	l.maxKeys = 3
	for _, k := range []string{"a", "b", "c"} {
		l.fail(k, loginUserThreshold)
		clock.advance(time.Second)
	}
	l.fail("d", loginUserThreshold)
	if len(l.entries) != 3 {
		t.Fatalf("entries: got %d want 3", len(l.entries))
	}
	if _, ok := l.entries["a"]; ok {
		t.Fatal("oldest entry not evicted")
	}
}

func TestLimitKeyIsBounded(t *testing.T) {
	long := string(make([]byte, 10000))
	if got := len(userKey(long)); got != loginMaxKeyLen {
		t.Fatalf("key length: got %d want %d", got, loginMaxKeyLen)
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

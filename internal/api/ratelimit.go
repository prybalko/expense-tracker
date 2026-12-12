package api

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	loginUserThreshold = 5
	loginIPThreshold   = 20
	loginBaseBlock     = time.Second
	loginMaxBlock      = 15 * time.Minute
	loginIdleTTL       = 15 * time.Minute
	loginMaxKeys       = 10000
	loginMaxKeyLen     = 128
)

type limitEntry struct {
	fails        int
	blockedUntil time.Time
	expires      time.Time
}

// loginLimiter counts failed logins per key and blocks with exponential backoff.
type loginLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*limitEntry
	maxKeys int
}

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{now: now, entries: make(map[string]*limitEntry), maxKeys: loginMaxKeys}
}

func ipKey(ip string) string { return truncate("ip:" + ip) }

func userKey(username string) string { return truncate("user:" + username) }

func truncate(s string) string {
	if len(s) > loginMaxKeyLen {
		// Clone so the map key does not pin the full attacker-sized string.
		return strings.Clone(s[:loginMaxKeyLen])
	}
	return s
}

// retryAfter returns the longest remaining block across keys, or 0.
func (l *loginLimiter) retryAfter(keys ...string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var longest time.Duration
	for _, k := range keys {
		if e := l.get(k, now); e != nil {
			longest = max(longest, e.blockedUntil.Sub(now))
		}
	}
	return longest
}

// fail records a failure and returns the block it started, or 0.
func (l *loginLimiter) fail(key string, threshold int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.get(key, now)
	if e == nil {
		l.makeRoom(now)
		e = &limitEntry{}
		l.entries[key] = e
	}
	e.fails++
	block := backoff(e.fails, threshold)
	if block > 0 {
		e.blockedUntil = now.Add(block)
	}
	e.expires = now.Add(block + loginIdleTTL)
	return block
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *loginLimiter) get(key string, now time.Time) *limitEntry {
	e, ok := l.entries[key]
	if !ok {
		return nil
	}
	if !now.Before(e.expires) {
		delete(l.entries, key)
		return nil
	}
	return e
}

func (l *loginLimiter) makeRoom(now time.Time) {
	if len(l.entries) < l.maxKeys {
		return
	}
	var oldestKey string
	var oldest time.Time
	for k, e := range l.entries {
		if !now.Before(e.expires) {
			delete(l.entries, k)
			continue
		}
		if oldestKey == "" || e.expires.Before(oldest) {
			oldestKey, oldest = k, e.expires
		}
	}
	if len(l.entries) >= l.maxKeys {
		delete(l.entries, oldestKey)
	}
}

func backoff(fails, threshold int) time.Duration {
	if fails < threshold {
		return 0
	}
	// Clamp before shifting: a large shift overflows Duration and goes negative.
	shift := min(fails-threshold, 30)
	return min(loginBaseBlock<<shift, loginMaxBlock)
}

// ParseTrustedProxies parses a comma-separated list of CIDRs.
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", part, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// clientIP uses the rightmost X-Forwarded-For entry only when the peer is a trusted proxy.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	addr := peer.Addr().Unmap()
	if !inPrefixes(addr, trusted) {
		return addr.String()
	}
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 {
		return addr.String()
	}
	parts := strings.Split(xff[len(xff)-1], ",")
	ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return addr.String()
	}
	return ip.Unmap().String()
}

func inPrefixes(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

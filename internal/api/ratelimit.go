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
	loginMaxConcurrent = 2
	maxUsernameLen     = 128
)

type failures struct {
	count int
	last  time.Time
}

type limiter struct {
	mu        sync.Mutex
	now       func() time.Time
	threshold int
	maxKeys   int
	m         map[string]failures
}

func newLimiter(threshold int, now func() time.Time) *limiter {
	return &limiter{now: now, threshold: threshold, maxKeys: loginMaxKeys, m: make(map[string]failures)}
}

func (l *limiter) retryAfter(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f, ok := l.get(key, now)
	if !ok {
		return 0
	}
	return max(0, l.blockedUntil(f).Sub(now))
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f, ok := l.get(key, now)
	if !ok {
		l.makeRoom(now)
	}
	l.m[key] = failures{count: f.count + 1, last: now}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

func (l *limiter) blockedUntil(f failures) time.Time {
	if f.count < l.threshold {
		return f.last
	}
	// Clamp the shift: large shifts overflow Duration.
	shift := min(f.count-l.threshold, 30)
	return f.last.Add(min(loginBaseBlock<<shift, loginMaxBlock))
}

func (l *limiter) get(key string, now time.Time) (failures, bool) {
	f, ok := l.m[key]
	if ok && !now.Before(l.blockedUntil(f).Add(loginIdleTTL)) {
		delete(l.m, key)
		return failures{}, false
	}
	return f, ok
}

func (l *limiter) makeRoom(now time.Time) {
	if len(l.m) < l.maxKeys {
		return
	}
	oldest := ""
	for k := range l.m {
		f, ok := l.get(k, now)
		if ok && (oldest == "" || f.last.Before(l.m[oldest].last)) {
			oldest = k
		}
	}
	if len(l.m) >= l.maxKeys {
		delete(l.m, oldest)
	}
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

func clientIP(r *http.Request, trusted []netip.Prefix) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	addr := peer.Addr().Unmap()
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 || !inPrefixes(addr, trusted) {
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

package api

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	loginUserThreshold = 5
	loginIPThreshold   = 20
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
	if f.count >= l.threshold {
		// Cap the shift before multiplying a duration.
		delay := loginBaseBlock << min(f.count-l.threshold, 30)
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
	if !inPrefixes(addr, trusted) {
		return addr.String()
	}
	for _, header := range slices.Backward(r.Header.Values("X-Forwarded-For")) {
		for _, part := range slices.Backward(strings.Split(header, ",")) {
			ip, err := netip.ParseAddr(strings.TrimSpace(part))
			if err != nil || ip.Zone() != "" {
				return addr.String()
			}
			addr = ip.Unmap()
			if !inPrefixes(addr, trusted) {
				return addr.String()
			}
		}
	}
	return addr.String()
}

func inPrefixes(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

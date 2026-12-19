package api

import (
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"expense-tracker/internal/auth"
	"expense-tracker/internal/storage"
)

// Server bundles the dependencies the JSON handlers need.
type Server struct {
	db             *storage.DB
	secureCookie   bool
	trustedProxies []netip.Prefix
	ipLimiter      *limiter
	userLimiter    *limiter
	loginSlots     chan struct{}
	lastLimitLog   atomic.Int64
	checkPassword  func(password, hash string) bool

	// renewMu/lastRenewal single-flight session renewal writes.
	renewMu     sync.Mutex
	lastRenewal map[string]time.Time
}

// NewServer constructs a Server.
func NewServer(db *storage.DB, secureCookie bool, trustedProxies []netip.Prefix) *Server {
	return &Server{
		db:             db,
		secureCookie:   secureCookie,
		trustedProxies: trustedProxies,
		ipLimiter:      newLimiter(loginIPThreshold, time.Now),
		userLimiter:    newLimiter(loginUserThreshold, time.Now),
		loginSlots:     make(chan struct{}, loginMaxConcurrent),
		checkPassword:  auth.CheckPassword,
		lastRenewal:    make(map[string]time.Time),
	}
}

// NewRouter wires every /api/* route.
func NewRouter(db *storage.DB, secureCookie bool, trustedProxies []netip.Prefix) http.Handler {
	s := NewServer(db, secureCookie, trustedProxies)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)

	protected := func(h http.HandlerFunc) http.Handler {
		return s.authMiddleware(h)
	}
	write := func(h http.HandlerFunc) http.Handler {
		return protected(func(w http.ResponseWriter, r *http.Request) {
			if s.checkGeneration(w, r) {
				h(w, r)
			}
		})
	}
	mux.Handle("POST /api/auth/logout", protected(s.handleLogout))
	mux.Handle("GET /api/auth/me", protected(s.handleMe))
	mux.Handle("GET /api/expenses", protected(s.handleListExpenses))
	mux.Handle("GET /api/expenses/changes", protected(s.handleListChanges))
	mux.Handle("GET /api/expenses/{id}", protected(s.handleGetExpense))
	mux.Handle("POST /api/expenses", write(s.handleCreateExpense))
	mux.Handle("PATCH /api/expenses/{id}", write(s.handleUpdateExpense))
	mux.Handle("DELETE /api/expenses/{id}", write(s.handleDeleteExpense))

	return mux
}

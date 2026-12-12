package api

import (
	"database/sql"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"expense-tracker/internal/auth"
)

// Unknown users still run bcrypt so timing does not reveal valid usernames.
var dummyHash = sync.OnceValue(func() string {
	hash, err := auth.HashPassword("dummy-password-for-timing")
	if err != nil {
		panic(err)
	}
	return hash
})

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type userResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	if len(username) > maxUsernameLen {
		writeError(w, http.StatusBadRequest, "invalid username or password")
		return
	}

	// Check the limiter only after taking a slot, so a burst cannot pass it in parallel.
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	case <-r.Context().Done():
		return
	}

	ip := clientIP(r, s.trustedProxies)
	if wait := max(s.ipLimiter.retryAfter(ip), s.userLimiter.retryAfter(username)); wait > 0 {
		secs := int(math.Ceil(wait.Seconds()))
		//nolint:gosec // Log injection mitigated by quoting
		log.Printf("api: login blocked ip=%q user=%q retry_after=%ds", ip, username, secs)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "too many login attempts, try again later")
		return
	}

	user, err := s.db.GetUserByUsername(username)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("api: get user: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	hash := dummyHash()
	if err == nil {
		hash = user.PasswordHash
	}
	if !s.checkPassword(req.Password, hash) || err != nil {
		s.ipLimiter.fail(ip)
		s.userLimiter.fail(username)
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.userLimiter.reset(username)

	token, err := auth.GenerateSessionToken()
	if err != nil {
		log.Printf("api: generate session token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	expiresAt := time.Now().Add(auth.SessionDuration)
	if err := s.db.CreateSession(token, user.ID, expiresAt); err != nil {
		log.Printf("api: create session: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	auth.SetSessionCookie(w, token, s.secureCookie)
	writeJSON(w, http.StatusOK, userResponse{ID: user.ID, Username: user.Username})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && cookie.Value != "" {
		if derr := s.db.DeleteSession(cookie.Value); derr != nil {
			log.Printf("api: delete session: %v", derr)
		}
	}
	auth.ClearSessionCookie(w, s.secureCookie)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	writeJSON(w, http.StatusOK, userResponse{ID: user.ID, Username: user.Username})
}

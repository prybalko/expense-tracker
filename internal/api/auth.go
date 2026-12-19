package api

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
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

	ip := clientIP(r, s.trustedProxies)
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		s.rejectLogin(w, ip, time.Second)
		return
	}

	// Keep limiter keys fixed-size without restricting existing usernames.
	digest := sha256.Sum256([]byte(username))
	userKey := string(digest[:])
	if wait := max(s.ipLimiter.retryAfter(ip), s.userLimiter.retryAfter(userKey)); wait > 0 {
		s.rejectLogin(w, ip, wait)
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
		s.userLimiter.fail(userKey)
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.userLimiter.reset(userKey)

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

func (s *Server) rejectLogin(w http.ResponseWriter, ip string, wait time.Duration) {
	seconds := int(math.Ceil(wait.Seconds()))
	now := time.Now().Unix()
	if last := s.lastLimitLog.Load(); now-last >= 60 && s.lastLimitLog.CompareAndSwap(last, now) {
		//nolint:gosec // IP is quoted.
		log.Printf("api: login throttled ip=%q retry_after=%ds", ip, seconds)
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Too many login attempts. Try again in %ds.", seconds))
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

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

// Unknown users still pay for one bcrypt so timing does not reveal valid usernames.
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
	ipK, userK := ipKey(ip), userKey(username)
	if wait := s.limiter.retryAfter(ipK, userK); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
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
		ipBlock := s.limiter.fail(ipK, loginIPThreshold)
		userBlock := s.limiter.fail(userK, loginUserThreshold)
		if block := max(ipBlock, userBlock); block > 0 {
			//nolint:gosec // Log injection mitigated by quoting
			log.Printf("api: login blocked ip=%q user=%q for %s", ip, username, block)
		}
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	s.limiter.reset(userK)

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

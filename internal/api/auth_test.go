package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"expense-tracker/internal/auth"
)

func TestHandleLogin(t *testing.T) {
	tests := []struct {
		name       string
		body       any
		wantStatus int
		wantCookie bool
	}{
		{
			name:       "happy path",
			body:       map[string]string{"username": "alice", "password": "hunter2"},
			wantStatus: http.StatusOK,
			wantCookie: true,
		},
		{
			name:       "wrong password",
			body:       map[string]string{"username": "alice", "password": "nope"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "unknown user",
			body:       map[string]string{"username": "bob", "password": "hunter2"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "missing fields",
			body:       map[string]string{"username": "alice"},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "blank username",
			body:       map[string]string{"username": "   ", "password": "hunter2"},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed json",
			body:       "{not json",
			wantStatus: http.StatusBadRequest,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t)
			req := buildRequest(t, http.MethodPost, "/api/auth/login", tc.body)
			rec := httptest.NewRecorder()
			env.server.handleLogin(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status: got %d want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			gotCookie := false
			for _, c := range rec.Result().Cookies() {
				if c.Name == auth.SessionCookieName && c.Value != "" {
					gotCookie = true
				}
			}
			if gotCookie != tc.wantCookie {
				t.Fatalf("cookie set: got %v want %v", gotCookie, tc.wantCookie)
			}
			if tc.wantStatus == http.StatusOK {
				var resp userResponse
				decodeBody(t, rec, &resp)
				if resp.Username != "alice" {
					t.Fatalf("username: got %q want alice", resp.Username)
				}
				if resp.ID != env.user.ID {
					t.Fatalf("id: got %d want %d", resp.ID, env.user.ID)
				}
			}
		})
	}
}

type passwordSpy struct {
	calls  int
	hashes []string
}

func (env *testEnv) spyPasswords() *passwordSpy {
	spy := &passwordSpy{}
	env.server.checkPassword = func(password, hash string) bool {
		spy.calls++
		spy.hashes = append(spy.hashes, hash)
		return hash == env.user.PasswordHash && password == "hunter2"
	}
	return spy
}

func (env *testEnv) login(username, password string) *httptest.ResponseRecorder {
	env.t.Helper()
	body := map[string]string{"username": username, "password": password}
	rec := httptest.NewRecorder()
	env.server.handleLogin(rec, buildRequest(env.t, http.MethodPost, "/api/auth/login", body))
	return rec
}

func TestLoginRateLimitBlocksBeforeBcrypt(t *testing.T) {
	env := newTestEnv(t)
	spy := env.spyPasswords()
	for i := range loginUserThreshold {
		if rec := env.login("alice", "wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: got %d want 401", i+1, rec.Code)
		}
	}
	calls := spy.calls
	rec := env.login("alice", "hunter2")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("blocked attempt: got %d want 429 (body=%q)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After: got %q want 1", got)
	}
	var resp errorEnvelope
	decodeBody(t, rec, &resp)
	if resp.Error == "" {
		t.Fatal("missing error message")
	}
	if spy.calls != calls {
		t.Fatalf("bcrypt ran for a blocked request")
	}
}

func TestLoginSuccessResetsUserCounter(t *testing.T) {
	env := newTestEnv(t)
	env.spyPasswords()
	for range loginUserThreshold - 1 {
		env.login("alice", "wrong")
	}
	if rec := env.login("alice", "hunter2"); rec.Code != http.StatusOK {
		t.Fatalf("correct password: got %d want 200", rec.Code)
	}
	for i := range loginUserThreshold - 1 {
		if rec := env.login("alice", "wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d after reset: got %d want 401", i+1, rec.Code)
		}
	}
	if rec := env.login("alice", "hunter2"); rec.Code != http.StatusOK {
		t.Fatalf("counter not reset: got %d want 200", rec.Code)
	}
}

func TestLoginUnknownUserRunsDummyBcrypt(t *testing.T) {
	env := newTestEnv(t)
	spy := env.spyPasswords()
	if rec := env.login("bob", "hunter2"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d want 401", rec.Code)
	}
	if spy.calls != 1 || spy.hashes[0] != dummyHash() {
		t.Fatalf("dummy bcrypt not run: calls=%d hashes=%v", spy.calls, spy.hashes)
	}
	for range loginUserThreshold - 1 {
		env.login("bob", "hunter2")
	}
	if rec := env.login("bob", "hunter2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("unknown user not limited: got %d want 429", rec.Code)
	}
}

func TestLoginPerIPLimit(t *testing.T) {
	env := newTestEnv(t)
	env.spyPasswords()
	for i := range loginIPThreshold {
		env.login(fmt.Sprintf("user%d", i), "wrong")
	}
	if rec := env.login("alice", "hunter2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("got %d want 429", rec.Code)
	}
}

func TestHandleLogout(t *testing.T) {
	env := newTestEnv(t)
	req := env.authedRequest(http.MethodPost, "/api/auth/logout", nil)
	rec := httptest.NewRecorder()
	env.server.handleLogout(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d want 200", rec.Code)
	}
	if _, err := env.db.ValidateSession(env.token); err == nil {
		t.Fatalf("expected session to be deleted, but it still validates")
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("session cookie was not cleared")
	}
}

func TestHandleMe(t *testing.T) {
	env := newTestEnv(t)
	req := env.withUser(buildRequest(t, http.MethodGet, "/api/auth/me", nil))
	rec := httptest.NewRecorder()
	env.server.handleMe(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d want 200", rec.Code)
	}
	var resp userResponse
	decodeBody(t, rec, &resp)
	if resp.ID != env.user.ID || resp.Username != env.user.Username {
		t.Fatalf("unexpected user response: %+v", resp)
	}
}

func TestHandleMeUnauthenticated(t *testing.T) {
	env := newTestEnv(t)
	req := buildRequest(t, http.MethodGet, "/api/auth/me", nil)
	rec := httptest.NewRecorder()
	env.server.handleMe(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: got %d want 401", rec.Code)
	}
}

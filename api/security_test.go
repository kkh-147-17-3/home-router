package api

import (
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"home-router/internal/config"
	"home-router/monitor"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *Server {
	c, err := config.Load("../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	c.Ddns.Token = "private-value"
	c.Ddns.UpdateURL = "https://example.test/private-value"
	hash, _ := bcrypt.GenerateFromPassword([]byte("test-only"), bcrypt.MinCost)
	c.Web.PasswordHash = string(hash)
	return NewServer(c, nil, nil, nil, nil, nil, "", "", nil, nil, monitor.NewAccessLog(10), nil)
}
func TestLogoutAndRedaction(t *testing.T) {
	s := fixture(t)
	h := s.handler()
	req := func(method, path string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"password":"test-only"}`))
		r.Header.Set("Content-Type", "application/json")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	path := "/api/system/config"
	if req("GET", path, nil).Code != 401 {
		t.Fatal("missing auth")
	}
	w := req("POST", "/api/auth/login", nil)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly {
		t.Error("cookie flags")
	}
	w = req("GET", path, cookie)
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-value") {
		t.Fatal("redaction failed")
	}
	if req("POST", "/api/auth/logout", cookie).Code != 204 || req("GET", path, cookie).Code != 401 {
		t.Fatal("logout failed")
	}
	s.sessions[cookie.Value] = session{expires: time.Now().Add(-time.Minute), idle: time.Now().Add(time.Minute), done: make(chan struct{})}
	if req("GET", path, cookie).Code != 401 {
		t.Fatal("expired session")
	}
}
func TestRollback(t *testing.T) {
	s := fixture(t)
	calls := 0
	s.applyNAT = func(c *config.Config, ip string) error {
		calls++
		if calls == 1 {
			return errors.New("partial")
		}
		return nil
	}
	if err := s.reconcile(s.cfg.Clone(), "", true); err == nil || calls != 2 {
		t.Fatal("rollback skipped")
	}
	calls = 0
	s.applyNAT = func(c *config.Config, ip string) error { calls++; return nil }
	if s.reconcile(&config.Config{}, "", true) == nil || calls != 2 {
		t.Fatal("rollback on write failure skipped")
	}
}

func TestLoginLimitAndOrigin(t *testing.T) {
	s := fixture(t)
	h := s.handler()
	const peer = "192.0.2.10"
	post := func(origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://router.test/api/auth/login", strings.NewReader(`{"password":"mismatch"}`))
		r.RemoteAddr = peer + ":1234"
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(ip string) int {
		r := httptest.NewRequest("GET", "https://router.test/api/auth/check", nil)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var status struct {
			RetryAfterSeconds int `json:"retryAfterSeconds"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &status); w.Code != http.StatusOK || err != nil {
			t.Fatalf("auth check returned %d, %v", w.Code, err)
		}
		return status.RetryAfterSeconds
	}
	assertRetryAfter := func(w *httptest.ResponseRecorder, wantStatus int) {
		t.Helper()
		delay, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if w.Code != wantStatus || err != nil || delay < 1 || delay > 300 {
			t.Fatalf("got status %d and Retry-After %q, want status %d and a delay in 1–300 seconds", w.Code, w.Header().Get("Retry-After"), wantStatus)
		}
	}
	if post("https://other.test").Code != http.StatusForbidden {
		t.Fatal("cross-origin write")
	}
	for i := 0; i < 4; i++ {
		if w := post(""); w.Code != http.StatusUnauthorized || w.Header().Get("Retry-After") != "" {
			t.Fatalf("attempt %d should fail without a retry delay", i+1)
		}
	}
	assertRetryAfter(post(""), http.StatusUnauthorized)
	assertRetryAfter(post(""), http.StatusTooManyRequests)
	if delay := check(peer); delay < 1 || delay > 300 {
		t.Fatalf("auth check during lockout returned retry delay %d", delay)
	}
	if delay := check("192.0.2.11"); delay != 0 {
		t.Fatalf("auth check from a different address returned retry delay %d", delay)
	}
	s.attempts[peer] = attempt{count: 5, until: time.Now().Add(-time.Second)}
	if delay := check(peer); delay != 0 {
		t.Fatalf("auth check after expiry returned retry delay %d", delay)
	}
	if w := post(""); w.Code != http.StatusUnauthorized || w.Header().Get("Retry-After") != "" {
		t.Fatal("expired lockout should allow a new attempt")
	}
}
func TestPartialDDNSUpdate(t *testing.T) {
	var c config.Config
	c.Ddns.Provider = "cloudflare"
	c.Ddns.ZoneID = "zone"
	c.Ddns.RecordID = "record"
	c.Ddns.Proxied = true
	c.Ddns.Token = "secret"
	patchDDNS(&c, ddnsConfigRequest{Provider: "cloudflare", Enabled: true, Domain: "example.test"})
	if c.Ddns.ZoneID != "zone" || !c.Ddns.Proxied || c.Ddns.Token != "secret" {
		t.Fatal("lost settings")
	}
	patchDDNS(&c, ddnsConfigRequest{Provider: "custom", Enabled: true, Domain: "example.test"})
	if c.Ddns.Token != "" {
		t.Fatal("reused credential")
	}
}

func TestPollingDoesNotExtendSession(t *testing.T) {
	s := fixture(t)
	deadline := time.Now().Add(time.Minute)
	done := make(chan struct{})
	s.sessions["test"] = session{expires: time.Now().Add(time.Hour), idle: deadline, done: done}
	r := httptest.NewRequest("GET", "/api/system/config", nil)
	r.AddCookie(&http.Cookie{Name: "session", Value: "test"})
	h := s.handler()
	h.ServeHTTP(httptest.NewRecorder(), r)
	if s.sessions["test"].idle != deadline {
		t.Fatal("background request extended session")
	}
	r.Header.Set("X-User-Activity", "1")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if !s.sessions["test"].idle.After(deadline) {
		t.Fatal("activity ignored")
	}
	s.prune(time.Now().Add(31 * time.Minute))
	select {
	case <-done:
	default:
		t.Fatal("session still open")
	}
}

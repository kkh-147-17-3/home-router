package api

import (
	"errors"
	"golang.org/x/crypto/bcrypt"
	"home-router/internal/config"
	"home-router/monitor"
	"net/http"
	"net/http/httptest"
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
	post := func(origin string) int {
		r := httptest.NewRequest("POST", "https://router.test/api/auth/login", strings.NewReader(`{"password":"mismatch"}`))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if post("https://other.test") != http.StatusForbidden {
		t.Fatal("cross-origin write")
	}
	for i := 0; i < 5; i++ {
		if post("") != 401 {
			t.Fatal("invalid limit")
		}
	}
	if post("") != 429 {
		t.Fatal("no limit")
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

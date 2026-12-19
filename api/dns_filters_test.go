package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	hdns "home-router/dns"
	"home-router/internal/config"
)

func TestDNSFilterChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	raw, err := os.ReadFile("../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an upgrade from a configuration without ad_filters.
	legacy := strings.Replace(string(raw), `  ad_filters: ["kakao", "naver"]`, "", 1)
	if err = os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil || !slices.Equal(c.Dns.AdFilters, []string{"kakao", "naver"}) {
		t.Fatal("defaults", err)
	}
	s := fixture(t)
	s.cfg = c
	s.blocker = hdns.NewBlocker(nil, nil)
	s.blocker.SetAdFilters(c.Dns.AdFilters)
	s.sessions["test"] = session{expires: time.Now().Add(time.Hour), idle: time.Now().Add(time.Minute), done: make(chan struct{})}
	handler := s.handler()
	post := func(body string, auth bool) int {
		r := httptest.NewRequest("POST", "/api/dns/blocker/filters", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.AddCookie(&http.Cookie{Name: "session", Value: "test"})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	const off = `{"id":"kakao","enabled":false}`
	if post(off, false) != 401 || post(`{"id":"unknown","enabled":true}`, true) != 400 || post(`{"id":"naver"}`, true) != 400 {
		t.Fatal("validation")
	}
	if post(off, true) != 200 || s.blocker.IsBlocked("serv.ds.kakao.com") || !s.blocker.IsBlocked("gfp.veta.naver.com") {
		t.Fatal("runtime filter selection")
	}
	if post(`{"id":"naver","enabled":false}`, true) != 200 {
		t.Fatal("disable remaining filter")
	}
	saved, err := config.Load(path)
	if err != nil || len(saved.Dns.AdFilters) != 0 {
		t.Fatal("empty selection not persisted", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if post(`{"id":"naver","enabled":true}`, true) != 500 || s.blocker.IsBlocked("gfp.veta.naver.com") || len(s.cfg.Dns.AdFilters) > 0 {
		t.Fatal("failed save modified runtime")
	}
}

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"home-router/internal/health"
)

func TestHealthEndpoints(t *testing.T) {
	s := fixture(t)
	handler := s.handler()
	var cookie *http.Cookie
	call := func(path string, want int) *httptest.ResponseRecorder {
		method := "GET"
		if path == "/api/auth/login" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(`{"password":"test-only"}`))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "private-value") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: status %d, expected %d or private data exposed", path, w.Code, want)
		}
		return w
	}
	const root = "/api/health/"
	for _, p := range []string{"summary", "incidents", "history", "incidents/x/context"} {
		call(root+p, 401)
	}
	cookie = call("/api/auth/login", 200).Result().Cookies()[0]
	if body := call(root+"summary", 200).Body.String(); !strings.Contains(body, `"enabled":false`) {
		t.Fatal(body)
	}
	call(root+"incidents", 503)
	call(root+"history", 503)
	h := health.New(s.cfg.Health, 7)
	s.SetHealth(h)
	h.Event("wan.test", "Test", health.Info, "test")
	call(root+"incidents/x/context", 404)
	call(root+"incidents/"+h.Incidents()[0].ID+"/context", 200)
	if body := call(root+"summary", 200).Body.String(); !strings.Contains(body, `"enabled":true`) || strings.Contains(body, s.cfg.Health.Database) {
		t.Fatal(body)
	}
	if body := call(root+"incidents", 200).Body.String(); !strings.Contains(body, `"wan.test"`) {
		t.Fatal(body)
	}
	for _, q := range []string{"?from=-1", "?to=0", "?from=2&to=1", "?from=1&to=86400002", "?range=-4", "?range=86400001", "?range=12&from=2", "?to=99999999999999999", "?to=abc", "?range=abc"} {
		call(root+"history"+q, 400)
	}
	for q, d := range map[string]int64{"": 3600000, "?range=86400000": 86400000, "?range=15000&to=16000": 15000, "?from=1000&to=2000": 1000} {
		w := call(root+"history"+q, 200)
		var data health.Series
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || data.To-data.From != d || data.Samples == nil {
			t.Fatal(q, err, data)
		}
	}
	call("/api/system/logs?at=-1", 400)
	call("/api/system/logs?at=invalid", 400)
	call("/api/system/logs?at=9999999999999999", 400)
	call("/api/system/logs?unit=unknown&at=180000", 400)
	call("/api/system/config", 200)
}

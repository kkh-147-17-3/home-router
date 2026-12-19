package api

import (
	"context"
	"encoding/json"
	"errors"
	"home-router/internal/config"
	"home-router/internal/security"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecurityAPI(t *testing.T) {
	s := fixture(t)
	cfg := config.DefaultSecurity()
	cfg.Database = filepath.Join(t.TempDir(), "db")
	j, err := security.Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	s.journal = j
	for _, name := range []string{"one", "two"} {
		s.sessions[name] = session{ref: "public-" + name, expires: time.Now().Add(time.Hour), idle: time.Now().Add(time.Minute), done: make(chan struct{})}
	}
	h := s.handler()
	send := func(path, body, token string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/security/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "session", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	send("alerts", "", "", 401)
	send("health", "", "one", 200)
	send("rules", "", "one", 200)
	send("rules/login_failure", `{"enabled":true,"version":1,"threshold":2,"window":5}`, "one", 200)
	send("rules/login_failure", `{"enabled":false,"version":1,"threshold":2,"window":5}`, "one", 409)
	send("rules/login_failure", `{"enabled":true,"version":2,"threshold":0,"window":5}`, "one", 400)
	for range 2 {
		j.TryRecord(security.Event{Kind: "auth.failure", Peer: "192.0.2.1"})
	}
	var alerts struct{ Items []struct{ ID string } }
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if err = json.Unmarshal([]byte(send("alerts?status=open", "", "one", 200)), &alerts); err != nil {
			t.Fatal(err)
		}
		if len(alerts.Items) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(alerts.Items) != 1 {
		t.Fatal(alerts)
	}
	path := "alerts/" + alerts.Items[0].ID
	send(path, "", "one", 200)
	send("alerts?country=KR", "", "one", 200)
	send("events", "", "one", 200)
	send("overview", "", "one", 200)
	send(path+"/notes", `{"note":"check","requestId":"test-note","revision":1}`, "one", 200)
	send(path+"/status", `{"status":"resolved","reason":"checked","requestId":"test-status","revision":2}`, "one", 200)
	if strings.Contains(send("sessions", "", "one", 200), `"two"`) {
		t.Fatal("cookie leaked")
	}
	done := s.sessions["two"].done
	send("sessions/public-two/revoke", `{"requestId":"test-revoke"}`, "one", 200)
	select {
	case <-done:
	default:
		t.Fatal("not closed")
	}
	send("health", "", "two", 401)
	send("health", "", "one", 200)
}

func TestJournalNATResults(t *testing.T) {
	s := fixture(t)
	for _, failRollback := range []bool{false, true} {
		calls := 0
		s.applyNAT = func(*config.Config, string) error {
			calls++
			if calls == 1 || failRollback {
				return errors.New("synthetic firewall failure")
			}
			return nil
		}
		var e security.Event
		if err := s.applyChange(s.cfg, "", false, &e); err == nil || calls != 2 || e.Apply != "failed" || e.Save != "skipped" || (e.Rollback == "failed") != failRollback {
			t.Fatal(e, calls)
		}
	}
}
func TestJournalFailedSave(t *testing.T) {
	s := fixture(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yml")
	b, err := os.ReadFile("../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	next, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	var event security.Event
	calls := 0
	s.applyNAT = func(*config.Config, string) error { calls++; return nil }
	if err = s.applyChange(next, "", true, &event); err == nil || calls != 2 || event.Save != "failed" || event.Rollback != "ok" || event.Apply != "ok" {
		t.Fatal(event, err)
	}
}
func TestJournalStreamReplay(t *testing.T) {
	s := fixture(t)
	c := config.DefaultSecurity()
	c.Database = filepath.Join(t.TempDir(), "db")
	j, err := security.Open(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	s.journal = j
	start, err := j.Overview(1)
	if err != nil {
		t.Fatal(err)
	}
	j.TryRecord(security.Event{Kind: "storage.gap", Target: "test"})
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		rows, _, _ := j.Changes(start["streamCursor"].(string))
		if len(rows) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, tc := range []struct{ cursor, expect string }{{start["streamCursor"].(string), "id: "}, {"stale.1", "event: resync"}} {
		req := httptest.NewRequest("GET", "/api/sse/security-alerts?after=ignored", nil)
		req.Header.Set("Last-Event-ID", tc.cursor)
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		w := httptest.NewRecorder()
		s.streamAlerts(w, req.WithContext(ctx))
		if !strings.Contains(w.Body.String(), tc.expect) || strings.Contains(w.Body.String(), "peerIp") {
			t.Fatal(w.Body.String())
		}
	}
}

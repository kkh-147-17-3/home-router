package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"home-router/internal/config"
	"home-router/internal/security"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) securityRoutes(m *http.ServeMux) {
	for _, route := range []string{"GET /api/security/overview", "GET /api/security/health", "GET /api/security/events", "GET /api/security/alerts", "GET /api/security/alerts/{id}", "POST /api/security/alerts/{id}/status", "POST /api/security/alerts/{id}/notes", "GET /api/security/rules", "POST /api/security/rules/{id}", "GET /api/security/sessions", "POST /api/security/sessions/{id}/revoke"} {
		m.HandleFunc(route, s.auth(s.securityRequest))
	}
	m.HandleFunc("GET /api/sse/security-alerts", s.auth(s.streamAlerts))
}
func securityResult(w http.ResponseWriter, data any, err error) {
	if err == nil {
		writeJSON(w, data)
		return
	}
	code, msg := 503, "security storage unavailable"
	switch {
	case errors.Is(err, security.ErrInvalid):
		code, msg = 400, "invalid request"
	case errors.Is(err, security.ErrMissing):
		code, msg = 404, "not found"
	case errors.Is(err, security.ErrConflict):
		code, msg = 409, "revision conflict"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	writeJSON(w, map[string]string{"error": msg})
}
func decodeSecurity(r *http.Request, item any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(item) == nil && dec.Decode(new(any)) == io.EOF
}
func (s *Server) securityRequest(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimPrefix(r.Pattern, r.Method+" /api/security/")
	id := r.PathValue("id")
	j := s.journal
	if route == "health" {
		health := j.Health()
		health["enabled"] = s.securityEnabled
		writeJSON(w, health)
		return
	}
	actor, ok := s.lookup(r, false)
	if !ok {
		w.WriteHeader(401)
		return
	}
	if strings.HasPrefix(route, "sessions") {
		s.sessionRequest(w, r, actor, id)
		return
	}
	if j == nil {
		securityResult(w, nil, errors.New("unavailable"))
		return
	}
	invalid := func() { securityResult(w, nil, security.ErrInvalid) }
	q := r.URL.Query()
	f := security.Filter{Limit: 50, Status: q.Get("status"), Severity: q.Get("severity"), Kind: q.Get("kind"), Rule: q.Get("rule"), Service: q.Get("service"), Device: q.Get("device"), Country: q.Get("country"), Peer: q.Get("ip"), Result: q.Get("result"), Cursor: q.Get("cursor"), ID: q.Get("eventId")}
	for name, dest := range map[string]*int64{"since": &f.Since, "from": &f.From, "to": &f.To} {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				invalid()
				return
			}
			*dest = n
		}
	}
	if f.To != 0 && f.To <= f.From {
		invalid()
		return
	}
	for name, dest := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 100000 {
				invalid()
				return
			}
			*dest = n
		}
	}
	if f.Limit < 1 || f.Limit > 200 {
		invalid()
		return
	}
	var data any
	var err error
	switch route {
	case "overview":
		hours := map[string]int{"": 24, "1h": 1, "24h": 24, "7d": 168, "30d": 720}[q.Get("range")]
		if hours == 0 {
			invalid()
			return
		}
		data, err = j.Overview(hours)
	case "events":
		data, err = j.Events(f)
	case "alerts":
		data, err = j.Alerts(f)
	case "alerts/{id}":
		data, err = j.Detail(id, f.Offset)
	case "alerts/{id}/status", "alerts/{id}/notes":
		var change security.Change
		if !decodeSecurity(r, &change) {
			invalid()
			return
		}
		action := "status"
		if strings.HasSuffix(route, "notes") {
			action = "note"
		}
		var rev int
		rev, err = j.Change(id, actor.ref, action, change)
		data = security.Row{"revision": rev}
	case "rules":
		var rules []security.Row
		rules, err = j.Rules()
		data = security.Row{"items": rules, "defaults": config.DefaultSecurity().Detection}
	case "rules/{id}":
		var input struct {
			Version   int   `json:"version"`
			Enabled   *bool `json:"enabled"`
			Threshold int   `json:"threshold"`
			Window    int   `json:"window"`
			Seconds   int   `json:"seconds"`
		}
		if !decodeSecurity(r, &input) || input.Enabled == nil {
			invalid()
			return
		}
		err = j.EditRule(actor.ref, security.Rule{ID: id, Version: input.Version, Rule: config.Rule{Enabled: *input.Enabled, Window: input.Window, Seconds: input.Seconds, Threshold: input.Threshold}})
		data = security.Row{"version": input.Version + 1}
	}
	securityResult(w, data, err)
}
func (s *Server) sessionRequest(w http.ResponseWriter, r *http.Request, actor session, id string) {
	if r.Method == "POST" {
		var v struct {
			Request string `json:"requestId"`
		}
		if !decodeSecurity(r, &v) || len(v.Request) < 8 || len(v.Request) > 128 {
			securityResult(w, nil, security.ErrInvalid)
			return
		}
	}
	now := time.Now()
	items := []security.Row{}
	revoked := false
	var target session
	s.sessMu.Lock()
	s.prune(now)
	for key, v := range s.sessions {
		if id != "" {
			if v.ref == id {
				target = v
				s.removeSession(key, v)
				revoked = true
			}
			continue
		}
		items = append(items, security.Row{"id": v.ref, "current": v.ref == actor.ref, "ip": v.peer, "created": v.created.UnixMilli(), "active": v.active.UnixMilli(), "expires": v.expires.UnixMilli(), "idle": v.idle.UnixMilli()})
	}
	s.sessMu.Unlock()
	if id == "" {
		writeJSON(w, items)
		return
	}
	if id == actor.ref {
		http.SetCookie(w, &http.Cookie{Name: "session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	}
	// Confirm the audit only after revocation and outside the session lock.
	recorded := !revoked || s.journal.RecordRevocation(actor.ref, target.ref, target.peer)
	writeJSON(w, security.Row{"revoked": revoked, "current": actor.ref == id, "auditAvailable": recorded})
}

func (s *Server) streamAlerts(w http.ResponseWriter, r *http.Request) {
	if s.journal == nil {
		http.Error(w, "unavailable", 503)
		return
	}
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("after")
	}
	ctrl := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for n := 0; ; n++ {
		rows, resync, err := s.journal.Changes(cursor)
		if err != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if resync {
			fmt.Fprint(w, "event: resync\ndata: {}\n\n")
			_ = ctrl.Flush()
			return
		}
		if n%15 == 0 {
			if _, err = fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		}
		for _, v := range rows {
			cursor = v["cursor"].(string)
			b, _ := json.Marshal(v)
			if _, err = fmt.Fprintf(w, "id: %s\ndata: %s\n\n", cursor, b); err != nil {
				return
			}
		}
		if (n%15 == 0 || len(rows) > 0) && ctrl.Flush() != nil {
			return
		}
		_ = ctrl.SetWriteDeadline(time.Time{})
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

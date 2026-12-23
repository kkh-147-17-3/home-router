package api

import (
	"home-router/internal/config"
	"home-router/internal/health"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (s *Server) SetHealth(t *health.Tracker) { s.health = t }

// Settings can be edited through the admin UI while the sampler is running.
func (s *Server) ForwardTargets() []config.PortForwardEntry {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return slices.Clone(s.cfg.PortForwarding)
}
func (s *Server) DDNSProxied() bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg.Ddns.Proxied
}

func (s *Server) handleHealthSummary(w http.ResponseWriter, _ *http.Request) {
	if s.health == nil {
		writeJSON(w, map[string]bool{"enabled": false})
		return
	}
	writeJSON(w, struct {
		Enabled bool `json:"enabled"`
		health.Snapshot
	}{true, s.health.Snapshot()})
}

func (s *Server) handleHealthHistory(w http.ResponseWriter, r *http.Request) {
	if s.health == nil {
		http.Error(w, "Health monitoring disabled", 503)
		return
	}
	now := time.Now().UnixMilli()
	to := now
	q := r.URL.Query()
	var err error
	if q.Has("to") {
		to, err = strconv.ParseInt(q.Get("to"), 10, 64)
	}
	if err != nil || to <= 0 || to > now+86400000 {
		http.Error(w, "invalid end time", 400)
		return
	}
	from := to - 3600000
	if q.Has("range") {
		span, e := strconv.ParseInt(q.Get("range"), 10, 64)
		if e != nil || span <= 0 || span > 86400000 || q.Has("from") {
			http.Error(w, "Choose one interval up to 24 hours", 400)
			return
		}
		from = to - span
	} else if q.Has("from") {
		from, err = strconv.ParseInt(q.Get("from"), 10, 64)
	}
	if err != nil || from < 0 || from >= to || to-from > 86400000 {
		http.Error(w, "Choose up to 24 hours", 400)
		return
	}
	writeJSON(w, s.health.Series(from, to))
}

func (s *Server) handleIncidents(w http.ResponseWriter, r *http.Request) {
	if s.health == nil {
		http.Error(w, "Health monitoring disabled", 503)
		return
	}
	writeJSON(w, s.health.Incidents())
}

func (s *Server) handleIncidentContext(w http.ResponseWriter, r *http.Request) {
	if s.health == nil {
		http.Error(w, "Health monitoring disabled", 503)
		return
	}
	inc, ok := s.health.Incident(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	out := map[string]any{"evidence": inc.Evidence}
	if s.history != nil && (strings.HasPrefix(inc.Key, "wan.") || inc.Key == "internet") {
		var end int64
		if inc.Status == "recovered" {
			end = inc.Last
		}
		before, after, err := s.history.WANObservations(r.Context(), inc.Start, end)
		if err == nil {
			out["wan"] = map[string]int64{"before": before, "after": after}
		}
	}
	writeJSON(w, out)
}

package api

import (
	"encoding/json"
	hdns "home-router/dns"
	"home-router/internal/adfilter"
	"home-router/internal/config"
	"home-router/internal/security"
	"net/http"
	"slices"
	"strings"
)

func (s *Server) handleDNSStats(w http.ResponseWriter, r *http.Request) {
	if s.queryLog == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}
	stats := s.queryLog.Stats()

	writeJSON(w, stats)
}

func (s *Server) handleDNSQueryLog(w http.ResponseWriter, r *http.Request) {
	if s.queryLog == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	f := eventFilter(r)
	q := r.URL.Query()
	f.Kind = "dns"
	f.Blocked = q.Get("blocked") == "true"
	f.Client = q.Get("client")
	f.Domain = q.Get("domain")
	if s.history != nil {
		s.list(w, f)
		return
	}
	out := []hdns.QueryEntry{}
	for _, e := range s.queryLog.Recent(1000000) {
		if f.Cursor != "" {
			if e.ID == f.Cursor {
				f.Cursor = ""
			}
			continue
		}
		if ts := e.Timestamp.UnixMilli(); ts < f.From || ts > f.To {
			continue
		}
		if f.Blocked && !e.Blocked || f.Client != "" && f.Client != e.ClientIP || !strings.Contains(e.Domain, strings.ToLower(f.Domain)) {
			continue
		}
		out = append(out, e)
		if len(out) == f.Limit {
			break
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleDNSCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.cache == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, s.cache.Stats())
}

func (s *Server) handleDNSBlockerStats(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, s.blocker.Stats())
}

func (s *Server) handleDNSFilter(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, "DNS not enabled", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil || !adfilter.Known(req.ID) {
		http.Error(w, "invalid DNS filter", http.StatusBadRequest)
		return
	}
	next := s.cfg.Clone()
	if slices.Contains(next.Dns.AdFilters, req.ID) != *req.Enabled {
		if *req.Enabled {
			next.Dns.AdFilters = append(next.Dns.AdFilters, req.ID)
		} else {
			next.Dns.AdFilters = slices.DeleteFunc(next.Dns.AdFilters, func(id string) bool { return id == req.ID })
		}
		if !s.commit(w, next) {
			return
		}
		s.blocker.SetAdFilters(next.Dns.AdFilters)
		action := "disabled"
		if *req.Enabled {
			action = "enabled"
		}
		s.audit(r, security.Event{Kind: "dns.filter", Target: req.ID, Outcome: action})
	}
	writeJSON(w, s.blocker.Stats())
}

func (s *Server) handleDNSBlockerReload(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}
	go s.blocker.Reload()
	writeJSON(w, map[string]string{"status": "ok", "message": "reload started"})
}

func (s *Server) handleDNSWhitelist(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	type whitelistResponse struct {
		Entries []string `json:"entries"`
		Sources []string `json:"sources"`
	}
	writeJSON(w, whitelistResponse{
		Entries: s.blocker.WhitelistEntries(),
		Sources: s.blocker.BlocklistSources(),
	})
}

type addWhitelistRequest struct {
	Domain string `json:"domain"`
}

func (s *Server) handleDNSAddWhitelist(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	var req addWhitelistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	if req.Domain == "" {
		http.Error(w, `{"error":"domain required"}`, http.StatusBadRequest)
		return
	}

	domain := config.Domain(req.Domain)
	if domain == "" {
		http.Error(w, "invalid domain", 400)
		return
	}
	next := s.cfg.Clone()
	next.Dns.Whitelist = append(next.Dns.Whitelist, domain)
	if !s.commit(w, next) {
		return
	}
	s.blocker.AddWhitelist(domain)
	s.audit(r, security.Event{Kind: "dns.whitelist", Target: domain, Outcome: "added"})
	writeJSON(w, map[string]string{"status": "ok"})
}

func (s *Server) handleDNSRemoveWhitelist(w http.ResponseWriter, r *http.Request) {
	if s.blocker == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	domain := r.PathValue("domain")
	if domain == "" {
		http.Error(w, `{"error":"domain required"}`, http.StatusBadRequest)
		return
	}

	domain = config.Domain(domain)
	next := s.cfg.Clone()
	next.Dns.Whitelist = slices.DeleteFunc(next.Dns.Whitelist, func(v string) bool { return v == domain })
	if !s.commit(w, next) {
		return
	}
	s.blocker.RemoveWhitelist(domain)
	s.audit(r, security.Event{Kind: "dns.whitelist", Target: domain, Outcome: "removed"})
	writeJSON(w, map[string]string{"status": "ok"})
}

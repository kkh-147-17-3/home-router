package api

import (
	"encoding/json"
	"home-router/internal/config"
	"net/http"
	"strings"
)

func (s *Server) handleDDNSStatus(w http.ResponseWriter, r *http.Request) {
	if s.ddns == nil {
		writeJSON(w, map[string]interface{}{
			"enabled": false,
		})
		return
	}

	status := s.ddns.Status()
	// Mask token
	resp := map[string]interface{}{
		"enabled":  status.Enabled,
		"provider": status.Provider,
		"domain":   status.Domain,
		"zoneId":   s.cfg.Ddns.ZoneID, "recordId": s.cfg.Ddns.RecordID, "proxied": s.cfg.Ddns.Proxied, "lastSuccessIp": status.LastSuccessIP, "lastSuccess": status.LastSuccess,
		"lastIp":     status.LastIP,
		"lastUpdate": status.LastUpdate,
		"lastError":  status.LastError,
	}
	writeJSON(w, resp)
}

func (s *Server) handleDDNSUpdate(w http.ResponseWriter, r *http.Request) {
	if s.ddns == nil {
		http.Error(w, `{"error":"ddns not configured"}`, http.StatusServiceUnavailable)
		return
	}

	if err := s.ddns.ForceUpdate(); err != nil {
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	writeJSON(w, map[string]string{"status": "ok"})
}

type ddnsConfigRequest struct {
	Enabled   bool   `json:"enabled"`
	Provider  string `json:"provider"`
	Domain    string `json:"domain"`
	Token     string `json:"token"`
	ZoneID    string `json:"zoneId"`
	RecordID  string `json:"recordId"`
	Proxied   *bool  `json:"proxied"`
	UpdateURL string `json:"updateUrl"`
}

func (s *Server) handleDDNSConfig(w http.ResponseWriter, r *http.Request) {
	var req ddnsConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	if req.Enabled {
		valid := []string{"cloudflare", "duckdns", "custom"}
		found := false
		for _, v := range valid {
			if req.Provider == v {
				found = true
				break
			}
		}
		if !found {
			http.Error(w, `{"error":"provider must be cloudflare, duckdns, or custom"}`, http.StatusBadRequest)
			return
		}
		if req.Domain == "" {
			http.Error(w, `{"error":"domain required"}`, http.StatusBadRequest)
			return
		}
	}

	next := s.cfg.Clone()
	patchDDNS(next, req)
	if !s.commit(w, next) {
		return
	}
	x := next.Ddns
	if s.ddns != nil {
		s.ddns.Reconfigure(x.Enabled, x.Provider, x.Domain, x.Token, x.ZoneID, x.RecordID, x.Proxied, x.UpdateURL)
	}
	writeJSON(w, map[string]string{"status": "ok"})
}
func patchDDNS(next *config.Config, req ddnsConfigRequest) {
	x := &next.Ddns
	if req.Provider != x.Provider || req.UpdateURL != "" && req.UpdateURL != x.UpdateURL {
		x.Token = ""
		x.ZoneID = ""
		x.RecordID = ""
		x.UpdateURL = ""
		x.Proxied = false
	}
	x.Enabled = req.Enabled
	x.Provider = req.Provider
	x.Domain = req.Domain
	if req.ZoneID != "" {
		x.ZoneID = req.ZoneID
	}
	if req.RecordID != "" {
		x.RecordID = req.RecordID
	}
	if req.Proxied != nil {
		x.Proxied = *req.Proxied
	}
	if req.UpdateURL != "" {
		x.UpdateURL = req.UpdateURL
	}
	if req.Token != "" && !strings.HasPrefix(req.Token, "***") {
		x.Token = req.Token
	}
}

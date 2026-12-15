package api

import (
	"encoding/json"
	"home-router/internal/config"
	"net"
	"net/http"
	"regexp"
	"slices"
)

func (s *Server) handleDHCPLeases(w http.ResponseWriter, r *http.Request) {
	if s.pool == nil {
		writeJSON(w, []struct{}{})
		return
	}
	writeJSON(w, s.pool.ActiveLeases())
}

func (s *Server) handleDHCPPool(w http.ResponseWriter, r *http.Request) {
	if s.pool == nil {
		http.Error(w, `{"error":"pool not available"}`, http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, s.pool.PoolInfo())
}

func (s *Server) handleDHCPStaticLeases(w http.ResponseWriter, r *http.Request) {
	if s.pool == nil {
		writeJSON(w, []struct{}{})
		return
	}
	writeJSON(w, s.pool.StaticLeaseList())
}

type addStaticLeaseRequest struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
}

var macRegex = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

func (s *Server) handleDHCPAddStaticLease(w http.ResponseWriter, r *http.Request) {
	if s.pool == nil {
		http.Error(w, `{"error":"pool not available"}`, http.StatusServiceUnavailable)
		return
	}

	var req addStaticLeaseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	if !macRegex.MatchString(req.MAC) {
		http.Error(w, `{"error":"invalid MAC address"}`, http.StatusBadRequest)
		return
	}

	ip := net.ParseIP(req.IP)
	if ip == nil {
		http.Error(w, `{"error":"invalid IP address"}`, http.StatusBadRequest)
		return
	}

	next := s.cfg.Clone()
	next.Dhcp.StaticLeases = append(next.Dhcp.StaticLeases, config.StaticLeaseEntry{Name: req.Name, MacAddress: req.MAC, IP: req.IP})
	s.changeStatic(w, next)
}
func (s *Server) handleDHCPRemoveStaticLease(w http.ResponseWriter, r *http.Request) {
	next := s.cfg.Clone()
	mac := config.MAC(r.PathValue("mac"))
	next.Dhcp.StaticLeases = slices.DeleteFunc(next.Dhcp.StaticLeases, func(e config.StaticLeaseEntry) bool { return e.MacAddress == mac })
	if len(next.Dhcp.StaticLeases) == len(s.cfg.Dhcp.StaticLeases) {
		http.Error(w, "not found", 404)
		return
	}
	s.changeStatic(w, next)
}
func (s *Server) changeStatic(w http.ResponseWriter, c *config.Config) {
	if err := c.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err := s.pool.UpdateStatic(c); err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	s.cfg = c
	writeJSON(w, map[string]string{"status": "ok"})
}

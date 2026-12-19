package api

import (
	"encoding/json"
	"fmt"
	"home-router/internal/config"
	"home-router/internal/security"
	"log"
	"net/http"
	"slices"
)

type portForwardResponse struct {
	Name         string `json:"name"`
	Protocol     string `json:"protocol"`
	ExternalPort int    `json:"externalPort"`
	InternalIP   string `json:"internalIp"`
	InternalPort int    `json:"internalPort"`
}

func (s *Server) handleNATPortForwards(w http.ResponseWriter, r *http.Request) {
	forwards := make([]portForwardResponse, 0, len(s.cfg.PortForwarding))
	for _, pf := range s.cfg.PortForwarding {
		forwards = append(forwards, portForwardResponse{
			Name:         pf.Name,
			Protocol:     pf.Protocol,
			ExternalPort: pf.ExternalPort,
			InternalIP:   pf.InternalIP,
			InternalPort: pf.InternalPort,
		})
	}
	writeJSON(w, forwards)
}

type addPortForwardRequest struct {
	Name         string `json:"name"`
	Protocol     string `json:"protocol"`
	ExternalPort int    `json:"externalPort"`
	InternalIP   string `json:"internalIp"`
	InternalPort int    `json:"internalPort"`
}

func (s *Server) handleNATAddPortForward(w http.ResponseWriter, r *http.Request) {
	var req addPortForwardRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	if req.Name == "" || req.Protocol == "" || req.ExternalPort == 0 || req.InternalIP == "" || req.InternalPort == 0 {
		http.Error(w, `{"error":"all fields required"}`, http.StatusBadRequest)
		return
	}

	if req.Protocol != "tcp" && req.Protocol != "udp" {
		http.Error(w, `{"error":"protocol must be tcp or udp"}`, http.StatusBadRequest)
		return
	}

	next := s.cfg.Clone()
	next.PortForwarding = append(next.PortForwarding, config.PortForwardEntry{Name: req.Name, Protocol: req.Protocol, ExternalPort: req.ExternalPort, InternalIP: req.InternalIP, InternalPort: req.InternalPort})
	s.replaceForwards(w, r, next)
}
func (s *Server) handleNATRemovePortForward(w http.ResponseWriter, r *http.Request) {
	next := s.cfg.Clone()
	next.PortForwarding = slices.DeleteFunc(next.PortForwarding, func(f config.PortForwardEntry) bool { return f.Name == r.PathValue("name") })
	if len(next.PortForwarding) == len(s.cfg.PortForwarding) {
		http.Error(w, "not found", 404)
		return
	}
	s.replaceForwards(w, r, next)
}
func (s *Server) commit(w http.ResponseWriter, next *config.Config) bool {
	if err := next.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return false
	}
	if err := next.Save(); err != nil {
		http.Error(w, "settings not saved", 500)
		return false
	}
	s.cfg = next
	return true
}
func (s *Server) replaceForwards(w http.ResponseWriter, r *http.Request, next *config.Config) {
	if err := next.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	added := len(next.PortForwarding) > len(s.cfg.PortForwarding)
	old, newRules := s.cfg.PortForwarding, next.PortForwarding
	if added {
		old, newRules = newRules, old
	}
	e := security.Event{Kind: "nat.forward.remove"}
	for _, f := range old {
		if !slices.Contains(newRules, f) {
			e.Target = fmt.Sprintf("%s/%d", f.Protocol, f.ExternalPort)
			e.Service = f.Name
			target := fmt.Sprintf("%s:%d", f.InternalIP, f.InternalPort)
			if added {
				e.Kind = "nat.forward.add"
				e.After = target
			} else {
				e.Before = target
			}
			break
		}
	}
	err := s.applyChange(next, s.wanIP, true, &e)
	if err == nil && s.journal != nil {
		e.Fingerprint = security.ForwardDigest(next.PortForwarding)
	}
	s.audit(r, e)
	if err != nil {
		log.Printf("[NAT] %v", err)
		http.Error(w, err.Error(), 500)
		return
	}
	s.cfg = next
	if s.updateCapture != nil {
		s.updateCapture(next.PortForwarding)
	}
	writeJSON(w, map[string]string{"status": "ok"})
}
func (s *Server) reconcile(next *config.Config, ip string, save bool) error {
	e := security.Event{Kind: "nat.reapply", Target: ip}
	err := s.applyChange(next, ip, save, &e)
	s.journal.TryRecord(e)
	return err
}
func (s *Server) applyChange(next *config.Config, ip string, save bool, e *security.Event) error {
	e.Outcome = "failure"
	e.Apply = "failed"
	e.Save = "skipped"
	e.Rollback = "not_needed"
	if s.applyNAT == nil {
		return fmt.Errorf("firewall unavailable")
	}
	err := s.applyNAT(next, ip)
	if err == nil {
		e.Apply = "ok"
	}
	if err == nil && save {
		err = next.Save()
		e.Save = "ok"
		if err != nil {
			e.Save = "failed"
		}
	}
	if err == nil {
		e.Outcome = "success"
		return nil
	}
	e.Rollback = "ok"
	if rollback := s.applyNAT(s.cfg, s.wanIP); rollback != nil {
		e.Rollback = "failed"
		return fmt.Errorf("firewall update and rollback failed, check router")
	}
	return fmt.Errorf("firewall update failed, previous rules restored")
}
func (s *Server) ChangeWAN(ip string) error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if err := s.reconcile(s.cfg, ip, false); err != nil {
		return err
	}
	s.SetWANIP(ip)
	return nil
}
func (s *Server) SetNetworkHooks(apply func(*config.Config, string) error, capture func([]config.PortForwardEntry)) {
	s.applyNAT = apply
	s.updateCapture = capture
}

package api

import (
	"home-router/internal/history"
	"home-router/monitor"
	"net/http"
	"strconv"
	"time"
)

func (s *Server) handleMonitorAccessLog(w http.ResponseWriter, r *http.Request) {
	if s.accessLog == nil {
		writeJSON(w, []struct{}{})
		return
	}

	f := eventFilter(r)
	if s.history != nil {
		s.list(w, f)
		return
	}
	writeJSON(w, s.accessLog.Search(f))
}
func eventFilter(r *http.Request) history.Filter {
	q := r.URL.Query()
	hours, _ := strconv.Atoi(q.Get("hours"))
	if hours != 1 && hours != 168 {
		hours = 24
	}
	end, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	now := time.Now().UnixMilli()
	if end <= 0 || end > now {
		end = now
	}
	n, _ := strconv.Atoi(q.Get("limit"))
	if n < 1 || n > 1000 {
		n = 200
	}
	kind := "wan"
	if q.Get("kind") == "request" {
		kind = "request"
	}
	port, _ := strconv.Atoi(q.Get("dest_port"))
	return history.Filter{From: end - int64(hours)*3600000, To: end, Kind: kind, Country: q.Get("country"), Source: q.Get("source_ip"), Port: port, Protocol: q.Get("protocol"), Limit: n, Cursor: q.Get("before")}
}
func (s *Server) list(w http.ResponseWriter, f history.Filter) {
	rows, err := s.history.List(f)
	if err != nil {
		http.Error(w, "history unavailable", 503)
		return
	}
	writeJSON(w, rows)
}
func (s *Server) handleGeo(w http.ResponseWriter, r *http.Request) {
	if s.history == nil {
		http.Error(w, "history unavailable", 503)
		return
	}
	f := eventFilter(r)
	rows, err := s.history.Groups(f)
	if err != nil {
		http.Error(w, "history unavailable", 503)
		return
	}
	writeJSON(w, map[string]any{"from": f.From, "to": f.To, "groups": rows})
}
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"serverTime": time.Now().UnixMilli(), "enabled": s.cfg.Monitor.Enabled,
		"running": s.accessLog.Running(), "verdictTracing": s.accessLog.Tracing(),
		"traceOverruns": s.accessLog.TraceOverruns.Load(),
		"sshJournal":    s.accessLog.SSHJournal(),
		"inspection":    s.accessLog.Inspecting(), "deepInspect": s.cfg.Monitor.DeepInspect,
		"geoBuiltAt": s.geoCache.Version(), "storage": s.history.Status(), "streamDrops": s.accessLog.Dropped.Load(),
	})
}

func (s *Server) handleMonitorStats(w http.ResponseWriter, r *http.Request) {
	if s.accessLog == nil {
		writeJSON(w, map[string]interface{}{
			"total_events":      0,
			"unique_source_ips": 0,
			"top_source_ips":    []struct{}{},
			"top_ports":         []struct{}{},
			"hourly":            map[string]int{},
		})
		return
	}

	writeJSON(w, s.accessLog.Stats())
}

func (s *Server) handleMonitorTraffic(w http.ResponseWriter, r *http.Request) {
	lanSubnet := s.cfg.Network.Lan.Subnet
	entries, err := monitor.ReadConntrack(lanSubnet)
	if err != nil {
		http.Error(w, `{"error":"failed to read conntrack: `+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	// Build hostname map from DHCP leases + static config
	hostnames := make(map[string]string)
	for _, sl := range s.cfg.Dhcp.StaticLeases {
		hostnames[sl.IP] = sl.Name
	}
	if s.pool != nil {
		for _, l := range s.pool.ActiveLeases() {
			if l.Hostname != "" {
				hostnames[l.IP] = l.Hostname
			}
		}
	}

	summary := monitor.BuildTrafficSummary(entries, hostnames)

	// ReverseDNS로 목적지 도메인 채우기 + Org 정보
	if s.dnsServer != nil && s.dnsServer.ReverseDNS != nil {
		for i := range summary.Hosts {
			for j := range summary.Hosts[i].TopDests {
				ep := &summary.Hosts[i].TopDests[j]
				ep.Domain = s.dnsServer.ReverseDNS.Lookup(summary.Hosts[i].IP, ep.IP)
				if ep.Domain == "" && s.geoCache != nil {
					ep.Org = s.geoCache.Lookup(ep.IP).Org
				}
			}
		}

	}

	writeJSON(w, summary)
}

func (s *Server) handleMonitorConnections(w http.ResponseWriter, r *http.Request) {
	lanSubnet := s.cfg.Network.Lan.Subnet
	entries, err := monitor.ReadConntrack(lanSubnet)
	if err != nil {
		http.Error(w, `{"error":"failed to read conntrack: `+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	// Optional filter by host
	host := r.URL.Query().Get("host")
	if host != "" {
		filtered := make([]monitor.ConnEntry, 0)
		for _, e := range entries {
			if e.SrcIP == host {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}

	// ReverseDNS로 목적지 도메인 채우기 + Org 정보
	if s.dnsServer != nil && s.dnsServer.ReverseDNS != nil {
		for i := range entries {
			entries[i].DstDomain = s.dnsServer.ReverseDNS.Lookup(entries[i].SrcIP, entries[i].DstIP)
			if entries[i].DstDomain == "" && s.geoCache != nil {
				entries[i].DstOrg = s.geoCache.Lookup(entries[i].DstIP).Org
			}
		}
	}

	if entries == nil {
		entries = make([]monitor.ConnEntry, 0)
	}
	writeJSON(w, entries)
}

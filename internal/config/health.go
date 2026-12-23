package config

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

// Health has its own database so routine metrics never evict security or DNS events.
type Health struct {
	Enabled              bool        `yaml:"enabled"`
	ActiveProbes         bool        `yaml:"active_probes"`
	Targets              []string    `yaml:"targets"`
	CheckForwards        bool        `yaml:"check_forwards"`
	HTTPChecks           []HTTPCheck `yaml:"http_checks,omitempty"`
	CloudflaredReadyPort int         `yaml:"cloudflared_ready_port,omitempty"`
	Database             string      `yaml:"database,omitempty"`
}

// A check references a TCP forward. Host is used only for virtual hosting
// and TLS verification, never as a dial destination.
type HTTPCheck struct {
	ExternalPort int    `yaml:"external_port"`
	Host         string `yaml:"host,omitempty"`
	HTTPS        bool   `yaml:"https,omitempty"`
}

func DefaultHealth() Health {
	return Health{Enabled: true, ActiveProbes: true, Targets: []string{"1.1.1.1", "8.8.8.8"}}
}

func (h *Health) validate(events string, other ...string) error {
	if !h.Enabled {
		return nil
	}
	if h.CloudflaredReadyPort < 0 || h.CloudflaredReadyPort > 65535 || len(h.HTTPChecks) > 8 {
		return fmt.Errorf("invalid health service check limits")
	}
	ports := map[int]bool{}
	for i, check := range h.HTTPChecks {
		if check.ExternalPort < 1 || check.ExternalPort > 65535 || ports[check.ExternalPort] || check.Host != "" && Domain(check.Host) == "" {
			return fmt.Errorf("invalid or duplicate health HTTP check")
		}
		ports[check.ExternalPort] = true
		if check.Host != "" {
			h.HTTPChecks[i].Host = Domain(check.Host)
		}
	}
	if h.ActiveProbes && (len(h.Targets) < 2 || len(h.Targets) > 4) {
		return fmt.Errorf("health.targets requires 2–4 different IPv4 addresses")
	}
	seen := map[string]bool{}
	for _, s := range h.Targets {
		ip, err := netip.ParseAddr(s)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || seen[s] {
			return fmt.Errorf("invalid or duplicate health target")
		}
		seen[s] = true
	}
	if h.Database == "" {
		h.Database = filepath.Join(filepath.Dir(events), "health.db")
	}
	p, err := filepath.Abs(h.Database)
	if err != nil || strings.ContainsAny(h.Database, "?#") || strings.HasPrefix(h.Database, "file:") {
		return fmt.Errorf("invalid health.database")
	}
	info, _ := os.Stat(p)
	for _, f := range append(other, events) {
		if f == "" {
			continue
		}
		q, _ := filepath.Abs(f)
		stat, _ := os.Stat(q)
		if p == q || p == q+"-wal" || p == q+"-shm" || q == p+"-wal" || q == p+"-shm" || (info != nil && stat != nil && os.SameFile(info, stat)) {
			return fmt.Errorf("health.database must have its own path")
		}
	}
	return nil
}

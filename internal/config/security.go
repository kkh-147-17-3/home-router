package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Rule struct {
	Enabled   bool `yaml:"enabled" json:"enabled"`
	Threshold int  `yaml:"threshold,omitempty" json:"threshold"`
	Window    int  `yaml:"window_minutes,omitempty" json:"window"`
	Seconds   int  `yaml:"threshold_seconds,omitempty" json:"seconds"`
}
type Security struct {
	Enabled   bool   `yaml:"enabled"`
	Database  string `yaml:"database"`
	MaxMB     int    `yaml:"max_mb"`
	Retention struct {
		Audit int `yaml:"audit_days"`
		Alert int `yaml:"alert_days"`
		Stats int `yaml:"stats_days"`
	} `yaml:"retention"`
	Dedup     int             `yaml:"dedup_minutes"`
	Detection map[string]Rule `yaml:"detection"`
}

func DefaultSecurity() Security {
	s := Security{Enabled: true, MaxMB: 64, Dedup: 10, Detection: map[string]Rule{
		"login_failure":       {Enabled: true, Threshold: 5, Window: 5},
		"suspicious_login":    {Enabled: true, Threshold: 5, Window: 10},
		"port_forward_change": {Enabled: true}, "port_forward_failure": {Enabled: true},
		"collector_failure": {Enabled: true, Seconds: 60}, "storage_failure": {Enabled: true},
		"blocklist_failure": {Enabled: true, Threshold: 3}, "new_device": {},
		"wan_concentration": {Window: 1, Threshold: 5}, "dns_anomaly": {Threshold: 20},
		"traffic_anomaly": {Threshold: 100}, "ddns_failure": {Threshold: 3, Window: 10}, "ad_filter_disabled": {},
	}}
	s.Retention.Audit = 90
	s.Retention.Alert = 90
	s.Retention.Stats = 90
	return s
}
func ValidRule(id string, r Rule) bool {
	d, ok := DefaultSecurity().Detection[id]
	valid := func(v, def, max int) bool { return def == 0 && v == 0 || def != 0 && v >= 1 && v <= max }
	max := 100
	if id == "traffic_anomaly" {
		max = 1048576
	}
	return ok && valid(r.Threshold, d.Threshold, max) && valid(r.Window, d.Window, 60) && valid(r.Seconds, d.Seconds, 3600)
}
func (s *Security) validate(db string, other ...string) error {
	if s.Database == "" {
		s.Database = filepath.Join(filepath.Dir(db), "security.db")
	}
	p, e := filepath.Abs(s.Database)
	if e != nil || strings.ContainsAny(s.Database, "?#") || strings.HasPrefix(s.Database, "file:") {
		return fmt.Errorf("invalid security.database")
	}
	fi, _ := os.Stat(p)
	for _, f := range append(other, db) {
		if f == "" {
			continue
		}
		q, _ := filepath.Abs(f)
		info, _ := os.Stat(q)
		if p == q || p == q+"-wal" || p == q+"-shm" || q == p+"-wal" || q == p+"-shm" || fi != nil && info != nil && os.SameFile(fi, info) {
			return fmt.Errorf("security.database must have its own path")
		}
	}
	if s.MaxMB < 8 || s.MaxMB > 4096 || s.Dedup < 1 || s.Dedup > 1440 {
		return fmt.Errorf("invalid security.max_mb or security.dedup_minutes")
	}
	for _, days := range []int{s.Retention.Audit, s.Retention.Alert, s.Retention.Stats} {
		if days < 1 || days > 3650 {
			return fmt.Errorf("invalid security.retention")
		}
	}
	defaults := DefaultSecurity().Detection
	for k, r := range s.Detection {
		d := defaults[k]
		if r.Threshold == 0 {
			r.Threshold = d.Threshold
		}
		if r.Window == 0 {
			r.Window = d.Window
		}
		if r.Seconds == 0 {
			r.Seconds = d.Seconds
		}
		if !ValidRule(k, r) {
			return fmt.Errorf("invalid security.detection rule")
		}
		defaults[k] = r
	}
	s.Detection = defaults
	return nil
}

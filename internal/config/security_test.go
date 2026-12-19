package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecurityCompatibility(t *testing.T) {
	b, err := os.ReadFile("../../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		options        string
		valid, enabled bool
	}{{"", true, true}, {"enabled: false", true, false}, {"max_mb: 1", false, false}, {"database: /var/lib/home-router/events.db", false, false}, {"detection: {unknown: {enabled: true}}", false, false}} {
		p := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(p, append(b, []byte("\nsecurity: {"+tc.options+"}\n")...), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(p)
		if (err == nil) != tc.valid || err == nil && (c.Security.Enabled != tc.enabled || len(c.Security.Detection) != 13) {
			t.Fatal(tc, err)
		}
	}
}

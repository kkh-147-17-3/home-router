package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHealthDefaultsAndIsolation(t *testing.T) {
	b, err := os.ReadFile("../../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b)
	a, end := strings.Index(raw, "\nhealth:"), strings.Index(raw, "\nddns:")
	if a < 0 || end <= a {
		t.Fatal("missing health example")
	}
	old := filepath.Join(t.TempDir(), "old.yaml")
	if err = os.WriteFile(old, []byte(raw[:a]+raw[end:]), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Health.Enabled || !c.Health.ActiveProbes || c.Health.CheckForwards || len(c.Health.Targets) != 2 || filepath.Base(c.Health.Database) != "health.db" {
		t.Fatal(c.Health)
	}
	d := c.Clone()
	d.Health.Targets[0] = "other"
	if c.Health.Targets[0] == "other" {
		t.Fatal("shared targets")
	}
}

func TestHealthValidation(t *testing.T) {
	// These are validation inputs only. Windows sandbox temp paths can
	// contain a '#' URI delimiter, which is intentionally rejected.
	dir := "testdata"
	db := filepath.Join(dir, "events.db")
	for _, list := range [][]string{{"8.8.8.8"}, {"8.8.8.8", "8.8.8.8"}, {"8.8.8.8", "10.0.0.2"}, {"8.8.8.8", "::1"}, {"8.8.8.8", "127.0.0.1"}, {"8.8.8.8", "localhost:123"}} {
		c := DefaultHealth()
		c.Targets = list
		if err := c.validate(db); err == nil {
			t.Fatal(list)
		}
	}
	for _, path := range []string{db, db + "-shm", db + "-wal", db + "?x", filepath.Join(dir, "leases.json")} {
		c := DefaultHealth()
		c.Database = path
		if err := c.validate(db, filepath.Join(dir, "leases.json")); err == nil {
			t.Fatal(path)
		}
	}
	c := Health{Enabled: true}
	if err := c.validate(db); err != nil {
		t.Fatal(err)
	}
	if c.Database != filepath.Join(dir, "health.db") {
		t.Fatal(c)
	}
	for _, checks := range [][]HTTPCheck{{{ExternalPort: 0}}, {{ExternalPort: 80, Host: "https://name/path"}}, {{ExternalPort: 443}, {ExternalPort: 443}}, {{ExternalPort: 80, Host: "bad\nheader"}}} {
		c.HTTPChecks = checks
		if err := c.validate(db); err == nil {
			t.Fatal(checks)
		}
	}
	c.HTTPChecks = []HTTPCheck{{ExternalPort: 443, Host: "Service.Example.", HTTPS: true}}
	if err := c.validate(db); err != nil || c.HTTPChecks[0].Host != "service.example" {
		t.Fatal(err, c)
	}
}

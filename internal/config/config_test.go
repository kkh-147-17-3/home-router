package config

import "testing"

func TestPreflight(t *testing.T) {
	c, err := Load("../../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"negative log size": func(d *Config) { d.Dns.LogSize = -1 },
		"gateway":           func(d *Config) { d.Dhcp.Server.Gateway = "" },
		"zero lease":        func(d *Config) { d.Dhcp.Server.LeaseTime = 0 },
		"web credentials":   func(d *Config) { d.Web.Enabled = true },
		"public DNS":        func(d *Config) { d.Dns.Listen = ":53" },
		"foreign host":      func(d *Config) { d.PortForwarding = []PortForwardEntry{{"test", "tcp", 443, "10.1.0.1", 443}} },
		"same NIC":          func(d *Config) { d.Network.Wan.MacAddress = d.Network.Lan.MacAddress },
	} {
		t.Run(name, func(t *testing.T) {
			d := c.Clone()
			change(d)
			if d.Validate() == nil {
				t.Error("accepted")
			}
		})
	}
}

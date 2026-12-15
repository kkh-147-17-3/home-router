package nat

import (
	"home-router/internal/config"
	"strings"
	"testing"
)

func TestRulesFollowWANAndRemainingForwards(t *testing.T) {
	c := &config.Config{}
	c.Network.Lan.Subnet = "10.12.1.1/22"
	first := config.PortForwardEntry{Name: "first", Protocol: "tcp", ExternalPort: 443, InternalIP: "10.12.2.12", InternalPort: 8443}
	second := first
	second.Name = "second"
	second.ExternalPort = 444
	c.PortForwarding = []config.PortForwardEntry{first, second}
	before, err := renderRules(c, "wan0", "192.0.2.1")
	if err != nil || !strings.Contains(before, "-s 10.12.0.0/22 -d 192.0.2.1") {
		t.Fatal(before, err)
	}
	c.PortForwarding = c.PortForwarding[1:]
	after, err := renderRules(c, "wan0", "192.0.2.2")
	if err != nil || strings.Contains(after, "192.0.2.1") || strings.Contains(after, "--dport 443 ") || !strings.Contains(after, "--dport 444 ") || !strings.Contains(after, "-d 192.0.2.2") || !strings.Contains(after, "-d 10.12.2.12 --dport 8443") {
		t.Fatal(after, err)
	}
	expired, err := renderRules(c, "wan0", "")
	if err != nil || strings.Contains(expired, "MASQUERADE") || !strings.Contains(expired, "-i wan0") {
		t.Fatal(expired, err)
	}
	if _, err = renderRules(c, "wan0", "invalid"); err == nil {
		t.Fatal("accepted invalid WAN IP")
	}
}

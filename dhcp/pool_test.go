package dhcp

import (
	"home-router/internal/config"
	"net"
	"testing"
	"time"
)

func TestReservationSurvivesRelease(t *testing.T) {
	c := &config.Config{}
	c.Dhcp.Server.LeaseTime = 3600
	s := config.StaticLeaseEntry{Name: "test", MacAddress: "02:00:00:00:00:01", IP: "192.168.1.3"}
	p := NewPool(net.ParseIP(s.IP), net.ParseIP("192.168.1.5"), "", []config.StaticLeaseEntry{s}, "")
	p.assign(s.MacAddress, "", c, true, nil)
	if len(p.ActiveLeases()) != 0 {
		t.Error("offer became a lease")
	}
	p.handleClientRequest(s.MacAddress, "", c)
	p.handleRelease(s.MacAddress)
	other := p.handleClientRequest("02:00:00:00:00:02", "", c)
	if other.String() != "192.168.1.4" {
		t.Fatal(other)
	}
	p.Leases["old"] = IPLease{net.ParseIP("192.168.1.5"), "old", time.Now().Add(-time.Minute)}
	if p.PoolInfo().TotalLeases != 1 || len(p.ActiveLeases()) != 1 {
		t.Fatal("expired lease counted")
	}
}

func TestOfferDeclineAndRestart(t *testing.T) {
	c := &config.Config{}
	c.Dhcp.Server.LeaseTime = 3600
	file := t.TempDir() + "/leases.json"
	pool := func() *Pool { return NewPool(net.ParseIP("192.168.2.2"), net.ParseIP("192.168.2.8"), file, nil, "") }
	p := pool()
	const mac = "02:01:02:03:04:05"
	ip := p.assign(mac, "", c, true, nil)
	p.handleDecline(mac, net.ParseIP("192.168.2.6"))
	if p.DeclinedIPs[ip.String()] {
		t.Fatal("unrelated decline")
	}
	p.handleDecline(mac, ip)
	next := p.assign(mac, "", c, true, nil)
	if next.Equal(ip) || next == nil || p.assign(mac, "", c, false, ip) != nil {
		t.Fatal("bad offer")
	}
	if !p.assign(mac, "device", c, false, next).Equal(next) {
		t.Fatal("bad ACK")
	}
	restored := pool()
	if !restored.Leases[mac].Address.Equal(next) || !restored.DeclinedIPs[ip.String()] {
		t.Fatal("restore")
	}
}

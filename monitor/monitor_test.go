package monitor

import (
	"home-router/internal/history"
	"net"
	"testing"
	"time"
)

func TestFilterBeforeLimit(t *testing.T) {
	a := NewAccessLog(300)
	a.Add(AccessEntry{Timestamp: time.Now(), DestPort: 80})
	for i := 0; i < 200; i++ {
		a.Add(AccessEntry{Timestamp: time.Now(), DestPort: 443})
	}
	if len(a.Filter(2, "", 0)) != 2 {
		t.Fatal("limit ignored")
	}
	a.Add(AccessEntry{Timestamp: time.Now(), Kind: "wan", CountryCode: "JP"})
	a.Add(AccessEntry{Timestamp: time.Now(), Kind: "request", CountryCode: "JP"})
	if len(a.Search(history.Filter{Limit: 10, Kind: "wan", Country: "JP"})) != 1 {
		t.Fatal("mixed event types")
	}
	if len(a.Filter(200, "", 80)) != 1 {
		t.Error("match lost")
	}
}
func TestPacketUnitsAndDelta(t *testing.T) {
	_, lan, _ := net.ParseCIDR("192.168.1.1/24")
	e, ok := parseConnLine("ipv4 2 tcp 6 80 ESTABLISHED src=192.168.1.2 dst=192.0.2.1 packets=7 src=192.0.2.1 dst=192.168.1.2 packets=2", lan)
	if !ok || e.BytesSent != 0 || e.PacketsSent != 7 || !e.BytesMissing {
		t.Fatal(e)
	}
	var o Outbound
	g := NewGeoIPCache("missing", nil)
	e.BytesMissing = false
	e.BytesSent = 20
	o.update([]ConnEntry{e}, g, nil)
	if len(o.Snapshot().Bytes) > 0 {
		t.Error("baseline replay")
	}
	e.BytesSent = 25
	o.update([]ConnEntry{e}, g, nil)
	if o.Snapshot().Bytes["??"] != 5 {
		t.Error("not delta")
	}
}
func TestCountryAndPrivacy(t *testing.T) {
	g := NewGeoIPCache("", nil)
	defer g.Close()
	if g.Version() == 0 || g.Lookup("192.168.1.1").CountryCode != "XX" || g.Lookup("8.8.8.8").CountryCode == "??" {
		t.Fatal("country database")
	}
	e, ok := parseLine("1700000000.100000 " + logPrefix + "SRC=192.0.2.1 DST=192.0.2.2 PROTO=TCP SPT=1234 DPT=443")
	if !ok || e.Action != "UNKNOWN" || e.Kind != "wan" || e.Timestamp.Unix() != 1700000000 {
		t.Fatal(e)
	}
}

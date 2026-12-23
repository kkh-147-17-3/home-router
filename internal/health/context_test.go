package health

import (
	"testing"
	"time"
)

func TestDetectionSnapshot(t *testing.T) {
	h := tracker(t)
	now := time.Now().UnixMilli()
	h.link(now-30000, "lan", OK, "old")
	h.link(now-200, "wan", OK, "up")
	h.check(now-100, "gateway", "Gateway", Warning, OK, "up", 1)
	for i := range 3 {
		h.check(now+int64(1000*i), "internet", "Internet", Critical, Failed, "no response", 3)
	}
	h.link(now+3000, "wan", Failed, "down later")
	inc, ok := h.Incident(h.latest["internet"].ID)
	if !ok || len(inc.Evidence) != 3 || inc.Evidence[0].Key != "wan.link" || inc.Evidence[0].Status != OK || inc.Evidence[2].Status != Failed {
		t.Fatal(inc)
	}
	inc.Evidence[0].Status = "edited"
	again, _ := h.Incident(inc.ID)
	if again.Evidence[0].Status != OK || h.Incidents()[0].Evidence != nil {
		t.Fatal("shared or unnecessary evidence")
	}
}

func TestConntrackDelta(t *testing.T) {
	old := conntrackCounters("entries drop early_drop insert_failed\n3 1 0 a\n3 2 2 0")
	next := conntrackCounters("entries insert_failed early_drop drop\n5 b 1 1\n5 1 2 3")
	h := tracker(t)
	a := App{MonitorEnabled: true, FlowAt: 1000, FlowRate: 2.3, Flows: []ClientFlows{{IP: "192.0.2.2", Count: 12, Rate: 2.3}}}
	h.conntrack(2000, nil, old, a)
	if h.current.Services.CTDrops != -1 || len(h.Incidents()) != 0 {
		t.Fatal("unexpected first delta")
	}
	h.conntrack(7000, old, next, a)
	v := h.current.Services
	if v.InsertFailed != 2 || v.EarlyDrops != 1 || v.CTDrops != 1 || len(h.Incidents()) != 2 || len(v.Flows) != 1 || v.FlowRate != 2.3 {
		t.Fatal(v)
	}
	h.conntrack(16000, next, nil, a)
	if h.current.Services.Flows != nil || h.current.Services.FlowRate != -1 || h.current.Services.CTDrops != -1 {
		t.Fatal("stale connections")
	}
}
func TestDNSAndDHCPEvents(t *testing.T) {
	h := tracker(t)
	h.Blocklist(false, true)
	h.Blocklist(true, true)
	for range 3 {
		h.DHCP("unassigned", 0)
	}
	h.DHCP("other_server", 0)
	h.application(10, App{HistoryOK: true}, h.dns.rotate(), true)
	if h.latest["dns.blocklist"].Status != "recovered" || h.latest["dhcp.other"] == nil || h.latest["dhcp.unassigned"].Status != "open" {
		t.Fatal(h.Incidents())
	}
	var w window
	p := w.add(10, "dns", "DNS timeout", -1, true)
	if p.Timeouts != 1 {
		t.Fatal(p)
	}
	for range 60 {
		p = w.add(11, "dns", "DNS", 2, true)
	}
	if p.Timeouts != 0 || p.Loss != 0 {
		t.Fatal(p)
	}
}

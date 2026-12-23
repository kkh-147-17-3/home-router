package health

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"home-router/internal/config"
)

func TestSystemCounters(t *testing.T) {
	a := parseCPU("cpu 10 0 0 90 0 0 0 0 50 0\ncpu0 0 0 0 0 0 0 0 0\ncpu2 0 0 0 10 0 0 0 0")
	b := parseCPU("cpu 30 0 10 140 10 0 10 0 200 0\ncpu0 0 0 0 10 0 0 0 0\ncpu2 5 0 0 15 0 0 0 0\ncpubad 5 0 0 0 0 0 0 0")
	var h Host
	usage(b, a, &h)
	if h.CPU != 40 || h.SoftIRQ != 10 || h.IOwait != 10 || len(h.Cores) != 3 || h.Cores[1] != -1 || h.Cores[2] != 50 {
		t.Fatalf("%+v", h)
	}
	parseMemory("MemTotal: 2000 kB\nMemAvailable: 950 kB\nSwapFree: 0 kB\n", &h)
	if h.Memory != 2000*1024 || h.Available != 950*1024 || h.Swap != -1 || h.SwapFree != 0 {
		t.Fatal(h)
	}
	if v := softDrops("ac 0c 00\n00 0a 00"); v != 22 || delta(v, 30) != -1 || delta(v, -1) != -1 || softDrops("") != -1 {
		t.Fatal(v)
	}
	usage(a, b, &Host{})
	if percent(-1, 100) != -1 || percent(1, 0) != -1 {
		t.Fatal("invalid measurement")
	}
}

func TestNICDeltasAndFallback(t *testing.T) {
	h := tracker(t)
	old := Interface{Name: "eth0", Link: OK, Changes: 20, Speed: 1000, Counters: map[string]int64{"rx_bytes": 5, "tx_bytes": 7, "rx_crc_errors": 2}}
	n := Interface{Name: old.Name, Link: OK, Changes: 22, Speed: 100, Counters: map[string]int64{"rx_bytes": 5_000_005, "tx_bytes": 1, "rx_crc_errors": 5}}
	rate(&n, old, 5)
	if n.RX != 8 || n.TX != -1 || n.Delta["rx_crc_errors"] != 3 {
		t.Fatal(n)
	}
	h.publishInterface(1000, "wan", old, Interface{})
	h.publishInterface(7000, "wan", n, old)
	for _, k := range []string{"wan.speed", "wan.flap", "wan.rx_crc_errors"} {
		if h.latest[k] == nil {
			t.Fatal(k, h.Incidents())
		}
	}
	h.link(8000, "wan", Failed, "down")
	h.publishInterface(7500, "wan", n, old)
	if h.current.Interfaces["wan"].Link != Failed {
		t.Fatal("stale poll overwrote netlink")
	}
	n.Name = "eth1"
	rate(&n, old, 5)
	if n.RX != -1 || len(n.Delta) != 0 {
		t.Fatal("counter migration")
	}
}

func TestRouteAndARP(t *testing.T) {
	gateway := binary.NativeEndian.Uint32([]byte{192, 0, 2, 1})
	raw := fmt.Sprintf("eth0 00000000 %08X 0003 0 0 100 00000000\neth1 00000000 00000000 0001 0 0 10 00000000\neth0 00000000 00000000 0000 0 0 10 00000000", gateway)
	gw, n, state := route(raw, "eth0")
	if gw != "192.0.2.1" || n != 2 || state != OK {
		t.Fatal(gw, n, state)
	}
	if _, _, state = route(raw, "unused"); state != Failed {
		t.Fatal(state)
	}
	if _, _, state = route("", "eth0"); state != Unknown {
		t.Fatal("missing route table should be unknown")
	}
	s := sampler{}
	h := tracker(t)
	for _, suffix := range []string{"01", "02"} {
		s.trackARP("192.0.2.1 0x1 0x2 02:00:00:00:00:"+suffix+" * eth0\n192.0.2.2 0x1 0x2 02:00:00:00:00:"+suffix+" * eth0", "eth0", "lan", gw, h)
	}
	if v := h.latest["network.arp.eth0"]; v == nil || v.Count != 1 || strings.Contains(v.Timeline[0].Detail, "02:00:") {
		t.Fatal(h.Incidents())
	}
}

func TestDowngradeAfterLongOutage(t *testing.T) {
	h := tracker(t)
	up := Interface{Name: "eth0", Link: OK, Speed: 1000}
	down := Interface{Name: "eth0", Link: Failed, Speed: -1}
	slow := Interface{Name: "eth0", Link: OK, Speed: 100}
	h.publishInterface(10000, "wan", up, Interface{})
	h.publishInterface(15000, "wan", down, up)
	h.publishInterface(20000, "wan", down, down)
	h.publishInterface(25000, "wan", slow, down)
	if h.latest["wan.speed"] == nil || h.latest["wan.link"].Duration != 10000 {
		t.Fatal(h.Incidents())
	}
}

func TestOwnedRules(t *testing.T) {
	s := Sources{WAN: "eth0", LAN: "eth1"}
	ports := []config.PortForwardEntry{{Protocol: "tcp", ExternalPort: 443, InternalPort: 8443, InternalIP: "192.0.2.11"}}
	n := `-A POSTROUTING -o eth0 -j MASQUERADE
-A PREROUTING -j HR-DNAT
-A POSTROUTING -j HR-SNAT
-A HR-DNAT -i eth0 -p tcp -m tcp --dport 443 -j DNAT --to-destination 192.0.2.11:8443`
	f := `-A FORWARD -j HOME-ROUTER
-A HOME-ROUTER -j HR-SERVICES
-A HOME-ROUTER -i eth1 -o eth0 -j ACCEPT
-A HOME-ROUTER -i eth1 -o eth1 -j ACCEPT
-A HOME-ROUTER -i eth0 -o eth1 -m state --state ESTABLISHED,RELATED -j ACCEPT
-A HR-SERVICES -d 192.0.2.11/32 -i eth0 -p tcp -m tcp --dport 8443 -m conntrack --ctstate DNAT -j ACCEPT`
	if state, why := rules(n, f, s, ports); state != OK {
		t.Fatal(why)
	}
	for _, k := range []string{"MASQUERADE", "--dport 443", "--state", "-d 192.0.2.11", "--ctstate", "-j HR-DNAT"} {
		if state, _ := rules(strings.ReplaceAll(n, k, k+"0"), strings.ReplaceAll(f, k, k+"0"), s, ports); state != Failed {
			t.Fatal("missing rule ignored", k)
		}
	}
}

func TestCorrectedErrorsByPort(t *testing.T) {
	h := tracker(t)
	prev := []PCI{{Address: "00:01.6", Device: "ath10k", Corrected: 55554}, {Address: "00:01.2", Device: "r8169", Corrected: 3}}
	now := time.Now().UnixMilli()
	for i := range 36 {
		n := append([]PCI(nil), prev...)
		n[0].Corrected++
		comparePCI(prev, n, h, now+int64(i)*90000)
		prev = n
	}
	events := h.Incidents()
	if len(events) != 1 || !events[0].Truncated || events[0].Count != 36 || events[0].Severity != Info || !strings.Contains(events[0].Timeline[0].Detail, "ath10k") {
		t.Fatal(events)
	}
	comparePCI(prev, []PCI{{Address: "00:01.2", Device: "r8169", Fatal: 1}}, h, now)
	if h.latest["hardware.aer.00:01.2"].Severity != Critical {
		t.Fatal(h.Incidents())
	}
}

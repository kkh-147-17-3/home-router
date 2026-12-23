package health

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestPartialReachability(t *testing.T) {
	for _, tt := range []struct {
		states []string
		n      int
		state  string
	}{
		{[]string{OK, Failed}, 1, OK}, {[]string{Unknown, Failed}, -1, Unknown}, {[]string{Failed, Failed}, 0, Failed}, {nil, -1, Unknown},
	} {
		var values []result
		for _, v := range tt.states {
			values = append(values, result{state: v})
		}
		if n, s, _ := internetState(values); n != tt.n || s != tt.state {
			t.Fatal(tt, n, s)
		}
	}
	h := tracker(t)
	h.observe("internet", "Internet", Critical, OK, "OK", 1)
	var w window
	for range 5 {
		h.probe("gateway", "Gateway", "192.0.2.1", &w, result{Failed, "ICMP", -1, true})
	}
	if h.Snapshot().Checks["gateway"].Status != Unknown || len(h.Incidents()) != 0 {
		t.Fatal(h.Incidents())
	}
}

func TestRollingDistribution(t *testing.T) {
	var w window
	var p Probe
	for i := 1; i <= 60; i++ {
		p = w.add(1, "one", "ICMP", float64(i), true)
	}
	if p.Average != 30.5 || p.P95 != 57 || p.P99 != 60 || p.Jitter != 1 || p.Loss != 0 {
		t.Fatal(p)
	}
	p = w.add(2, "one", "TCP 443", -1, true)
	if p.Samples != 60 || p.Loss != 1.67 || p.Average != 31 || p.RTT != -1 {
		t.Fatal(p)
	}
	p = w.add(3, "two", "ICMP", -1, false)
	if p.Samples != 0 || p.Average != -1 || p.Loss != -1 || p.Maximum != -1 {
		t.Fatal(p)
	}
}

func TestLocalDNSProbe(t *testing.T) {
	for _, success := range []bool{true, false} {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
			r := new(dns.Msg)
			r.SetReply(q)
			if success && len(q.Question) == 1 && q.Question[0].Name == "." && q.Question[0].Qtype == dns.TypeSOA {
				r.Answer = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: ".", Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 60}, Ns: "server.test.", Mbox: "root.test."}}
			} else {
				r.Rcode = dns.RcodeServerFailure
			}
			_ = w.WriteMsg(r)
		})}
		done := make(chan error, 1)
		go func() { done <- srv.ActivateAndServe() }()
		r := dnsCheck(context.Background(), pc.LocalAddr().String())
		_ = srv.Shutdown()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if !r.measured || r.state != status(success) || (r.rtt >= 0) != success || !success && !strings.Contains(r.method, "SERVFAIL") {
			t.Fatal(r)
		}
	}
}

func TestQualityAndPassiveActivity(t *testing.T) {
	h := tracker(t)
	base := time.Now().UnixMilli()
	for i := range 20 {
		h.points = append(h.points, Point{At: base + int64(i)*5000, RTT: 6, RX: .3, TX: .3})
	}
	h.current.Interfaces["wan"] = Interface{RX: 12}
	for i := range 3 {
		h.quality(base+110000+int64(i)*5000, Probe{RTT: 85, Samples: 60, Jitter: 12, Loss: 0})
	}
	if h.Snapshot().Checks["quality.loaded"].Status != Failed {
		t.Fatal(h.Snapshot().Checks)
	}
	for i := range 100 {
		h.Query(float64(i+1), i < 3, i >= 10, i == 4, i == 5)
	}
	h.DHCP("ack", 123*time.Millisecond)
	a := h.dns.rotate()
	if a.n != 100 || a.hits != 90 || a.failed != 3 || a.stale != 1 || a.overlap != 1 || a.maxDHCP != 123 || a.replies != 1 {
		t.Fatal(a)
	}
	h.application(base, App{HistoryOK: true, Capacity: 10, Free: 4, DNSReady: true}, a, true)
	v := h.Snapshot()
	if v.Checks["dns.failure"].Status != Failed || v.Services.DNSP95 != 95 || v.Services.DNSP99 != 99 {
		t.Fatal(v.Services)
	}
	for range 12 {
		a = h.dns.rotate()
	}
	if a.n != 0 || a.replies != 0 || quantile(a.latencies, 95) != -1 {
		t.Fatal(a)
	}
	h.WANLease("retry", time.Time{})
	h.WANLease("nak", time.Time{})
	h.WANLease("bound", time.Now().Add(time.Hour))
	if i := h.latest["wan.lease"]; i == nil || i.Severity != Critical || i.Status != "recovered" || i.Count != 1 || len(i.Timeline) != 3 {
		t.Fatal(i)
	}
}

func TestSeriesBucketsAndGaps(t *testing.T) {
	h := tracker(t)
	h.points = []Point{{At: 1, Internet: 0}, {At: 1000, Internet: -1, RTT: -1, Drops: -1}, {At: 6000, Internet: 0, RTT: 18, Drops: 5}, {At: 11000, Internet: 1, RTT: 2, Drops: 2}, {At: 100000, Internet: 1, RTT: 4, Drops: 1}, {At: 5000000, Internet: 0}}
	s := h.Series(1000, 3601000)
	if s.Interval != 10000 || s.Measured != 4 || len(s.Samples) != 3 || s.Attempts != 3 || s.Successes != 2 || s.Samples[0].Drops != 5 || s.Samples[0].RTT != 18 || s.Samples[0].Internet != 0 {
		t.Fatal(s)
	}
	s = h.Series(1000, 86401000)
	if len(s.Samples) != 2 || s.Samples[0].Drops != 8 || s.Samples[0].RTT != 18 || s.Samples[0].Internet != 0 {
		t.Fatal(s)
	}
	if h.Series(500000, 200).Measured != 0 {
		t.Fatal("reversed range")
	}
}

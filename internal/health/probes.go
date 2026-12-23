package health

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

type result struct {
	state    string
	method   string
	rtt      float64
	measured bool
}

func device(name string) func(string, string, syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) { err = bindDevice(fd, name) }); e != nil {
			return e
		}
		return err
	}
}

// Bind to the WAN adapter to avoid reporting a successful test through a
// different default route. Match a fresh nonce so unrelated ICMP is ignored.
func echo(ctx context.Context, iface, ip string) result {
	unavailable := result{Unknown, "ICMP unavailable", -1, false}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() {
		return unavailable
	}
	lc := net.ListenConfig{Control: device(iface)}
	c, err := lc.ListenPacket(ctx, "ip4:icmp", "0.0.0.0")
	if err != nil {
		return unavailable
	}
	defer c.Close()
	var data [16]byte
	rand.Read(data[:])
	req := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: int(data[0])<<8 | int(data[1]), Seq: int(data[2]), Data: data[:]}}
	payload, err := req.Marshal(nil)
	if err != nil {
		return unavailable
	}
	start := time.Now()
	c.SetDeadline(start.Add(950 * time.Millisecond))
	fail := result{Failed, "ICMP", -1, true}
	if _, err = c.WriteTo(payload, &net.IPAddr{IP: net.IP(addr.AsSlice())}); err != nil {
		return fail
	}
	var buf [512]byte
	for ctx.Err() == nil {
		n, peer, err := c.ReadFrom(buf[:])
		if err != nil {
			return fail
		}
		if peer.String() != ip {
			continue
		}
		msg, e := icmp.ParseMessage(1, buf[:n])
		if e != nil || msg.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		if rep, ok := msg.Body.(*icmp.Echo); ok && bytes.Equal(rep.Data, data[:]) {
			return result{OK, "ICMP", round(float64(time.Since(start).Microseconds()) / 1000), true}
		}
	}
	return unavailable
}

func external(ctx context.Context, iface, ip string) result {
	r := echo(ctx, iface, ip)
	if r.state == OK || ctx.Err() != nil {
		return r
	}
	d := net.Dialer{Timeout: 1200 * time.Millisecond, Control: device(iface)}
	c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip, "443"))
	if err == nil {
		c.Close()
		r.state, r.method = OK, "TCP 443"
	} else if r.measured {
		r.method = "ICMP + TCP 443"
	} else {
		// A denied raw socket is not evidence of a broken connection.
		r.method = "ICMP unavailable · TCP 443 failed"
	}
	return r
}

func dnsCheck(ctx context.Context, server string) result {
	if net.ParseIP(server) != nil {
		server = net.JoinHostPort(server, "53")
	}
	q := new(dns.Msg)
	q.SetQuestion(".", dns.TypeSOA)
	start := time.Now()
	client := dns.Client{Timeout: 1800 * time.Millisecond}
	answer, _, err := client.ExchangeContext(ctx, q, server)
	if err == nil && answer != nil && answer.Truncated {
		client.Net = "tcp"
		answer, _, err = client.ExchangeContext(ctx, q, server)
	}
	r := result{Failed, "DNS", -1, true}
	if err == nil && answer != nil {
		hasSOA := slices.ContainsFunc(answer.Answer, func(record dns.RR) bool {
			soa, ok := record.(*dns.SOA)
			return ok && soa.Hdr.Name == "." && soa.Hdr.Class == dns.ClassINET
		})
		if answer.Rcode == dns.RcodeSuccess && !answer.Truncated && hasSOA {
			r.state = OK
			r.rtt = round(float64(time.Since(start).Microseconds()) / 1000)
		} else {
			r.method = "DNS " + dns.RcodeToString[answer.Rcode]
		}
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		r.method = "DNS timeout"
	}
	return r
}

func (t *Tracker) probe(key, label, target string, w *window, r result) Probe {
	at := time.Now().UnixMilli()
	p := w.add(at, target, r.method, r.rtt, r.measured)
	detail := target + " · " + r.method
	if r.rtt >= 0 {
		detail += fmt.Sprintf(" · %.2f ms", r.rtt)
	} else if r.state == Failed {
		detail += " · no valid response"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.current.Probes[key] = p
	state := r.state
	if key == "gateway" && state == Failed && t.current.Checks["internet"].Status == OK {
		state = Unknown
		detail += " · Internet reachable, ICMP may be filtered"
	}
	t.check(at, key, label, Warning, state, detail, 3)
	return p
}

func (t *Tracker) gateway(ctx context.Context, src Sources) {
	var w window
	every(ctx, 2*time.Second, func() {
		gateway, _, state := route(read("/proc/net/route"), src.WAN)
		if gateway == "" || gateway == "0.0.0.0" || state != OK {
			t.probe("gateway", "Gateway", "No WAN gateway", &w, result{Unknown, "ICMP", -1, false})
			return
		}
		t.probe("gateway", "Gateway", gateway, &w, echo(ctx, src.WAN, gateway))
	})
}

func (t *Tracker) dnsChecks(ctx context.Context, src Sources) {
	servers := append([]string{src.DNS}, src.Upstreams[:min(len(src.Upstreams), 8)]...)
	windows := make([]window, len(servers))
	every(ctx, 30*time.Second, func() {
		var group sync.WaitGroup
		for i, server := range servers {
			group.Go(func() {
				key, label := "dns.upstream."+strconv.Itoa(i), "Upstream "+strconv.Itoa(i)
				if i == 0 {
					key, label = "dns.local", "Local DNS"
				}
				r := dnsCheck(ctx, server)
				if ctx.Err() == nil {
					t.probe(key, label, server, &windows[i], r)
				}
			})
		}
		group.Wait()
	})
}

func internetState(results []result) (int, string, string) {
	reachable, unknown := 0, 0
	for _, v := range results {
		if v.state == OK {
			reachable++
		}
		if v.state == Unknown {
			unknown++
		}
	}
	detail := fmt.Sprintf("%d of %d targets responded", reachable, len(results))
	if reachable > 0 {
		return 1, OK, detail
	}
	if unknown > 0 || len(results) == 0 {
		return -1, Unknown, "External checks unavailable"
	}
	return 0, Failed, "No response over ICMP or TCP 443"
}

func (t *Tracker) internet(ctx context.Context, src Sources, windows []window) (int, Probe) {
	if !t.cfg.ActiveProbes {
		return -1, Probe{}
	}
	rs := make([]result, len(t.cfg.Targets))
	var group sync.WaitGroup
	for i, ip := range t.cfg.Targets {
		group.Go(func() { rs[i] = external(ctx, src.WAN, ip) })
	}
	group.Wait()
	if ctx.Err() != nil {
		return -1, Probe{}
	}
	measured, state, detail := internetState(rs)
	t.observe("internet", "Internet reachability", Critical, state, detail, 3)
	var first Probe
	for i, r := range rs {
		ip := t.cfg.Targets[i]
		p := t.probe("internet."+ip, ip, ip, &windows[i], r)
		if i == 0 {
			first = p
		}
	}
	return measured, first
}

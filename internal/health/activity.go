package health

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

// Bounded samples for passive DNS and DHCP metrics. No client identifiers,
// names, packet bodies, or unbounded per-domain time series are retained.
type activity struct {
	mu       sync.Mutex
	current  traffic
	previous []traffic
}

type traffic struct {
	n, failed, stale, hits, overlap, replies int
	unassigned                               int
	maxDHCP                                  float64
	latencies                                []float64
}

func (t *Tracker) Query(ms float64, failed, cached, stale, overlap bool) {
	a := &t.dns
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &a.current
	v.n++
	if failed {
		v.failed++
	}
	if cached {
		v.hits++
	}
	if stale {
		v.stale++
	}
	if overlap {
		v.overlap++
	}
	if len(v.latencies) < 1024 {
		v.latencies = append(v.latencies, ms)
	} else {
		v.latencies[(v.n-1)%1024] = ms
	}
}

func (t *Tracker) DHCP(event string, elapsed time.Duration) {
	if t == nil {
		return
	}
	switch event {
	case "listening":
		t.observe("dhcp.listener", "LAN DHCP listener", Critical, OK, "DHCP server bound on LAN", 1)
	case "stopped":
		t.observe("dhcp.listener", "LAN DHCP listener", Critical, Failed, "DHCP server stopped. Waiting for the LAN interface.", 1)
	case "other_server":
		t.Event("dhcp.other", "Alternate DHCP server selected", Warning, "A client selected another DHCP server. Check the expected servers and relays on the LAN.")
	case "unassigned":
		t.dns.mu.Lock()
		t.dns.current.unassigned++
		t.dns.mu.Unlock()
	case "declined":
		t.Event("dhcp.decline", "DHCP address declined", Warning, "A client rejected an offered address. Check for a duplicate IP.")
	case "conflict":
		t.Event("dhcp.conflict", "Address already in use", Warning, "ARP answered before the address was assigned.")
	case "save_failed":
		t.Event("dhcp.storage", "Lease write failed", Critical, "Could not persist DHCP leases.")
	case "send_failed":
		t.Event("dhcp.send", "DHCP response failed", Critical, "Could not send a LAN DHCP response.")
	case "offer", "ack":
		ms := float64(elapsed.Microseconds()) / 1000
		a := &t.dns
		a.mu.Lock()
		a.current.replies++
		a.current.maxDHCP = max(ms, a.current.maxDHCP)
		a.mu.Unlock()
		if ms >= 1000 {
			t.Event("dhcp.slow", "Slow DHCP response", Warning, fmt.Sprintf("%s took %.0f ms", event, ms))
		}
	}
}

// rotate every five seconds. Sorting is outside both the packet path and
// the tracker's publication lock.
func (a *activity) rotate() traffic {
	a.mu.Lock()
	a.previous = append(a.previous, a.current)
	if len(a.previous) > 12 {
		a.previous = a.previous[1:]
	}
	a.current = traffic{}
	a.mu.Unlock()
	var v traffic
	for _, s := range a.previous {
		v.n += s.n
		v.failed += s.failed
		v.stale += s.stale
		v.hits += s.hits
		v.overlap += s.overlap
		v.replies += s.replies
		v.unassigned += s.unassigned
		v.maxDHCP = max(v.maxDHCP, s.maxDHCP)
		v.latencies = append(v.latencies, s.latencies...)
	}
	slices.Sort(v.latencies)
	return v
}

func (t *Tracker) Blocklist(ok, cached bool) {
	if t == nil {
		return
	}
	detail := "Blocklist download succeeded"
	if !ok {
		detail = "Download failed. No saved snapshot."
		if cached {
			detail = "Download failed. Using the previous snapshot."
		}
	}
	t.observe("dns.blocklist", "Blocklist update", Warning, status(ok), detail, 1)
}

func (t *Tracker) WANLease(result string, expiry time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().UnixMilli()
	state, detail, severity := Failed, "Renewal failed. Retrying while the lease is valid.", Warning
	switch result {
	case "bound":
		t.current.Services.LeaseExpiry = expiry.UnixMilli()
		state, detail = OK, "WAN lease acknowledged"
	case "expired", "nak":
		t.current.Services.LeaseExpiry = 0
		severity, detail = Critical, "WAN lease lost ("+result+")"
	case "retry":
		if t.current.Services.LeaseExpiry == 0 {
			detail = "Waiting for a WAN DHCP lease"
		}
	}
	t.check(now, "wan.lease", "WAN DHCP lease", severity, state, detail, 1)
}

func (t *Tracker) WANAddress(ip string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.current.Services
	if s.WANIP != "" && s.WANIP != ip {
		message := "The WAN IPv4 address changed."
		if ip == "" {
			message = "The WAN IPv4 address was removed."
		}
		t.event(time.Now().UnixMilli(), "wan.address", "WAN address change", Info, message)
	}
	s.WANIP = ip
}

func (t *Tracker) WANApplied(ok bool) {
	if t == nil {
		return
	}
	detail := "WAN address, route and NAT reconciled"
	if !ok {
		detail = "Could not apply the WAN address, route or NAT rules. Retrying."
	}
	t.observe("wan.apply", "WAN configuration", Critical, status(ok), detail, 1)
}

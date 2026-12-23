package health

import (
	"context"
	"fmt"
	"home-router/internal/config"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Sources snapshots application-owned state without taking its locks from
// the API or from inside the health tracker's mutex.
type Sources struct {
	WAN, LAN, DNS, CertFile string
	Upstreams               []string
	App                     func() App
	Forwards                func() []config.PortForwardEntry
}

type App struct {
	FlowAt                  int64
	FlowRate                float64
	Flows                   []ClientFlows
	Free, Capacity          int
	DNSReady                bool
	CacheSize, CacheLimit   int
	Evictions               uint64
	MonitorEnabled, Running bool
	Overruns, Dropped       uint64
	DDNS, DDNSMismatch      bool
	DDNSName, DDNSIP        string
	DDNSProxied             bool
	HistoryOK               bool
}

func (s Sources) role(name string) string {
	if name == s.WAN {
		return "wan"
	}
	if name == s.LAN {
		return "lan"
	}
	return ""
}

func every(ctx context.Context, interval time.Duration, f func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		f()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (t *Tracker) Run(ctx context.Context, src Sources) {
	t.mu.RLock()
	empty := !t.hasHistory
	t.mu.RUnlock()
	var group sync.WaitGroup
	if empty {
		group.Go(func() { t.journal(ctx, src, true) })
	}
	group.Go(func() { t.watchLinks(ctx, src) })
	group.Go(func() { t.journal(ctx, src, false) })
	group.Go(func() { t.slowChecks(ctx, src) })
	if t.cfg.ActiveProbes {
		group.Go(func() { t.gateway(ctx, src) })
		if src.DNS != "" {
			group.Go(func() { t.dnsChecks(ctx, src) })
		}
	}
	windows := make([]window, len(t.cfg.Targets))
	s := sampler{interfaces: map[string]Interface{}}
	var lastDrops uint64
	var historyDrops uint64
	var previousCT map[string]int64
	every(ctx, 5*time.Second, func() {
		// Snapshot the interfaces before any blocking network measurements.
		now := time.Now()
		at := now.UnixMilli()
		for role, name := range map[string]string{"wan": src.WAN, "lan": src.LAN} {
			old := s.interfaces[role]
			current := nic(name, old, now.Sub(s.at).Seconds())
			t.mu.Lock()
			t.publishInterface(at, role, current, old)
			t.mu.Unlock()
			s.interfaces[role] = current
		}
		s.at = now
		h := s.host(filepath.Dir(t.cfg.Database))
		gw, n, state := route(read("/proc/net/route"), src.WAN)
		s.trackARP(read("/proc/net/arp"), src.WAN, src.LAN, gw, t)
		forwarding := read("/proc/sys/net/ipv4/ip_forward")
		count := value("/proc/sys/net/netfilter/nf_conntrack_count")
		limit := value("/proc/sys/net/netfilter/nf_conntrack_max")
		ct := conntrackCounters(read("/proc/net/stat/nf_conntrack"))
		app := src.App()
		activity := t.dns.rotate()
		internet, primary := t.internet(ctx, src, windows)
		if ctx.Err() != nil {
			return
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		t.current.Services.Gateway = gw
		t.current.Services.Connections, t.current.Services.Limit = count, limit
		t.check(at, "wan.route", "WAN default route", Critical, state, fmt.Sprintf("%d IPv4 default routes · WAN gateway %s", n, gw), 3)
		if state != Unknown {
			t.check(at, "wan.multiple", "Competing default routes", Warning, status(n <= 1), fmt.Sprintf("%d IPv4 defaults in the main table", n), 2)
		} else {
			t.check(at, "wan.multiple", "Competing default routes", Warning, Unknown, "Route table unavailable", 2)
		}
		f := Unknown
		if forwarding != "" {
			f = status(forwarding == "1")
		}
		t.check(at, "nat.forward", "IPv4 forwarding", Critical, f, "net.ipv4.ip_forward = "+forwarding, 2)
		t.threshold(at, "nat.conntrack", "Conntrack utilization", percent(count, limit), 85, "%", 2)
		t.conntrack(at, previousCT, ct, app)
		previousCT = ct
		t.system(at, h)
		t.application(at, app, activity, src.DNS != "")
		if app.Dropped > lastDrops {
			t.event(at, "collector.drops", "Monitoring data lost", Warning, fmt.Sprintf("%d additional dropped records or stream messages", app.Dropped-lastDrops))
		}
		writerOK := t.store != nil && !t.store.failed.Load()
		t.check(at, "collector.storage", "Health history writer", Warning, status(writerOK), "Dedicated health database", 2)
		if t.store != nil {
			if missed := t.store.dropped.Load(); missed > historyDrops {
				t.event(at, "collector.missed", "Health records lost", Warning, fmt.Sprintf("%d writes missed since last sample", missed-historyDrops))
				historyDrops = missed
			}
		}
		lastDrops = app.Dropped
		t.quality(at, primary)
		t.sample(at, internet, primary)
		t.prune(at)
	})
	group.Wait()
}

func (t *Tracker) threshold(at int64, key, label string, v, limit float64, unit string, strikes int) {
	state, detail := Unknown, "No measurement"
	if v >= 0 {
		state = status(v < limit)
		detail = fmt.Sprintf("%.2f%s · threshold %.0f%s", v, unit, limit, unit)
	}
	t.check(at, key, label, Warning, state, detail, strikes)
}

func (t *Tracker) system(at int64, h Host) {
	prev := t.current.Host
	comparePCI(prev.PCI, h.PCI, t, at)
	t.current.Host = h
	t.threshold(at, "system.cpu", "CPU utilization", h.CPU, 90, "%", 3)
	busiest := -1.0
	if len(h.Cores) > 0 {
		busiest = slices.Max(h.Cores)
	}
	t.threshold(at, "system.core", "Busiest core", busiest, 98, "%", 4)
	t.threshold(at, "system.softirq", "SoftIRQ CPU time", h.SoftIRQ, 25, "%", 3)
	t.threshold(at, "system.iowait", "I/O wait", h.IOwait, 20, "%", 3)
	if h.SoftDrops > 0 {
		t.event(at, "system.softdrops", "Network backlog drops", Warning, fmt.Sprintf("%d softnet drops since last sample", h.SoftDrops))
	}
	t.threshold(at, "system.memory", "Memory utilization", percent(h.Memory-h.Available, h.Memory), 92, "%", 3)
	t.threshold(at, "system.disk", "History disk usage", percent(h.Disk-h.DiskFree, h.Disk), 90, "%", 3)
	t.threshold(at, "system.temperature", "Highest sensor temperature", h.Temperature, 85, " °C", 3)
	t.threshold(at, "runtime.fd", "File descriptor use", percent(h.FD, h.FDLimit), 85, "%", 3)
	t.threshold(at, "runtime.gc", "GC pause", h.Pause, 100, " ms", 1)
	t.check(at, "system.ntp", "Clock synchronization", Warning, h.NTP, "Kernel synchronization flag · "+h.NTP, 12)
	if t.current.At > 0 && at-t.current.At > 15000 {
		t.event(at, "collector.gap", "Observation gap", Warning, fmt.Sprintf("No sample for %.1f s", float64(at-t.current.At)/1000))
	}
}

func (t *Tracker) application(at int64, app App, a traffic, dnsEnabled bool) {
	s := &t.current.Services
	if app.Overruns > s.TraceOverruns {
		t.event(at, "collector.trace", "WAN trace overrun", Warning, fmt.Sprintf("+%d trace overruns", app.Overruns-s.TraceOverruns))
	}
	s.TraceOverruns = app.Overruns
	s.PoolFree, s.PoolSize = app.Free, app.Capacity
	if app.Capacity > 0 {
		t.check(at, "dhcp.pool", "Available DHCP addresses", Critical, status(app.Free > 0), fmt.Sprintf("%d of %d dynamic addresses free", app.Free, app.Capacity), 2)
	}
	s.DHCPReplies, s.DHCPMax = a.replies, round(a.maxDHCP)
	s.DHCPUnassigned = a.unassigned
	t.check(at, "dhcp.unassigned", "Unanswered DHCP requests", Warning, status(a.unassigned < 3), fmt.Sprintf("%d requests without an address in the last minute", a.unassigned), 1)
	s.DNSRequests, s.DNSHits, s.DNSFailed, s.DNSStale, s.DNSOverlap = a.n, a.hits, a.failed, a.stale, a.overlap
	s.DNSP95, s.DNSP99 = quantile(a.latencies, 95), quantile(a.latencies, 99)
	if dnsEnabled {
		if app.Evictions > s.Evictions+100 && s.CacheLimit > 0 {
			t.event(at, "dns.eviction", "DNS cache turnover", Info, fmt.Sprintf("%d entries removed", app.Evictions-s.Evictions))
		}
		s.CacheSize, s.CacheLimit, s.Evictions = app.CacheSize, app.CacheLimit, app.Evictions
		t.check(at, "dns.listener", "DNS listener", Critical, status(app.DNSReady), "Local UDP and TCP listeners", 3)
		t.check(at, "dns.failure", "DNS query failures", Warning, status(a.failed < 3 && a.stale < 3), fmt.Sprintf("Last minute · %d failed, %d stale of %d", a.failed, a.stale, a.n), 1)
		t.check(at, "dns.overlap", "Overlapping DNS misses", Warning, status(a.overlap < 10 || 5*a.overlap < a.n), fmt.Sprintf("Last minute · %d simultaneous misses of %d requests", a.overlap, a.n), 2)
		if a.n >= 100 && app.CacheLimit > 0 {
			t.check(at, "dns.hits", "Low DNS cache hit rate", Info, status(10*a.hits >= a.n), fmt.Sprintf("%.1f%% of %d queries · influenced by traffic mix", percent(int64(a.hits), int64(a.n)), a.n), 3)
		} else {
			t.check(at, "dns.hits", "Low DNS cache hit rate", Info, Unknown, "Waiting for 100 queries in a minute", 1)
		}
		if a.n >= 10 {
			t.threshold(at, "dns.slow", "DNS response P95", s.DNSP95, 250, " ms", 2)
		} else {
			t.check(at, "dns.slow", "DNS response P95", Warning, Unknown, "Waiting for 10 queries in a minute", 1)
		}
	}
	if app.MonitorEnabled {
		t.check(at, "collector.wan", "WAN observation stream", Warning, status(app.Running), "Access log collector", 3)
	}
	t.check(at, "collector.events", "Event history", Warning, status(app.HistoryOK), "DNS and WAN history writer", 3)
	if app.DDNS {
		t.check(at, "service.ddns", "DDNS update", Warning, status(!app.DDNSMismatch), "Last successful update compared with WAN address", 2)
	} else {
		t.forgetLocked("service.ddns")
		t.forgetLocked("service.ddns.lookup")
	}
}

func (t *Tracker) quality(at int64, p Probe) {
	if !t.cfg.ActiveProbes {
		return
	}
	t.threshold(at, "quality.latency", "High latency", p.RTT, 150, " ms", 3)
	if p.Samples < 20 {
		return
	}
	t.threshold(at, "quality.jitter", "High jitter", p.Jitter, 30, " ms", 2)
	if p.Loss == 100 && p.Method == "TCP 443" {
		t.check(at, "quality.loss", "ICMP loss", Warning, Unknown, "TCP responds but ICMP may be filtered", 1)
	} else {
		t.threshold(at, "quality.loss", "ICMP loss", p.Loss, 5, "%", 2)
	}
	// An observed correlation, not a saturating speed test. Compare loaded
	// latency with this target's recent low-traffic baseline.
	var idle []float64
	for i := len(t.points) - 1; i >= 0 && t.points[i].At >= at-900000; i-- {
		v := t.points[i]
		if v.RTT >= 0 && v.RX >= 0 && v.TX >= 0 && v.RX+v.TX < 2 {
			idle = append(idle, v.RTT)
		}
	}
	wan := t.current.Interfaces["wan"]
	if len(idle) >= 10 && p.RTT >= 0 && wan.RX >= 0 && wan.TX >= 0 {
		slices.Sort(idle)
		base := quantile(idle, 50)
		busy := wan.RX+wan.TX >= 10
		t.check(at, "quality.loaded", "Latency under load", Warning, status(!busy || p.RTT < base+50), fmt.Sprintf("%.1f ms vs %.1f ms idle at %.1f Mb/s · possible queuing", p.RTT, base, wan.RX+wan.TX), 3)
	} else {
		t.check(at, "quality.loaded", "Latency under load", Warning, Unknown, "Waiting for an idle baseline and ICMP replies", 1)
	}
}

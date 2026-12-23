// Package health records network and host observations independently of the
// user interface. Times on the wire are Unix milliseconds.
package health

import (
	"home-router/internal/config"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	OK       = "ok"
	Unknown  = "unknown"
	Failed   = "failed"
	Pending  = "pending"
	Critical = "critical"
	Warning  = "warning"
	Info     = "info"
)

type Check struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
	At       int64  `json:"at"`
	Since    int64  `json:"since"`
}

type Transition struct {
	At     int64  `json:"at"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// Evidence is frozen at detection. Do not use a live check to explain an
// old incident, and do not copy hostnames, IPs, or response data into it.
type Evidence struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	At     int64  `json:"at"`
	Status string `json:"status"`
}

type Incident struct {
	ID        string       `json:"id"`
	Key       string       `json:"key"`
	Label     string       `json:"label"`
	Severity  string       `json:"severity"`
	Status    string       `json:"status"` // open, recovered, interrupted or event
	Start     int64        `json:"start"`
	Last      int64        `json:"last"`
	Duration  int64        `json:"durationMs"` // completed down intervals only
	Count     int          `json:"count"`
	Timeline  []Transition `json:"timeline"`
	Truncated bool         `json:"truncated,omitempty"`
	Evidence  []Evidence   `json:"evidence,omitempty"`
	Imported  bool         `json:"imported,omitempty"`
	dirty     bool
	restored  bool
}

type Interface struct {
	Name     string           `json:"name"`
	Link     string           `json:"link"`
	Speed    int64            `json:"speed"`
	Duplex   string           `json:"duplex"`
	Driver   string           `json:"driver"`
	Bus      string           `json:"bus"`
	Power    string           `json:"power"`
	Changes  int64            `json:"changes"`
	RX       float64          `json:"rx"`
	TX       float64          `json:"tx"`
	Counters map[string]int64 `json:"counters"`
	Delta    map[string]int64 `json:"delta"`
}

type Host struct {
	Kernel      string    `json:"kernel"`
	Uptime      int64     `json:"uptime"`
	Cores       []float64 `json:"cores"`
	CPU         float64   `json:"cpu"`
	SoftIRQ     float64   `json:"softIRQ"`
	IOwait      float64   `json:"ioWait"`
	SoftDrops   int64     `json:"softDrops"`
	Memory      int64     `json:"memory"`
	Available   int64     `json:"available"`
	Swap        int64     `json:"swap"`
	SwapFree    int64     `json:"swapFree"`
	Disk        int64     `json:"disk"`
	DiskFree    int64     `json:"diskFree"`
	Temperature float64   `json:"temperature"`
	FD          int64     `json:"fd"`
	FDLimit     int64     `json:"fdLimit"`
	NTP         string    `json:"ntp"`
	Goroutines  int       `json:"goroutines"`
	Heap        uint64    `json:"heap"`
	Sys         uint64    `json:"sys"`
	GCs         uint32    `json:"gcs"`
	Pause       float64   `json:"pause"`
	PCI         []PCI     `json:"pci"`
}

type PCI struct {
	Address   string `json:"address"`
	Device    string `json:"device"`
	Corrected int64  `json:"corrected"`
	Fatal     int64  `json:"fatal"`
	NonFatal  int64  `json:"nonFatal"`
}

type Probe struct {
	Target   string  `json:"target"`
	Method   string  `json:"method"`
	At       int64   `json:"at"`
	RTT      float64 `json:"rtt"`
	Average  float64 `json:"average"`
	Maximum  float64 `json:"maximum"`
	P95      float64 `json:"p95"`
	P99      float64 `json:"p99"`
	Jitter   float64 `json:"jitter"`
	Loss     float64 `json:"loss"`
	Samples  int     `json:"samples"`
	Timeouts int     `json:"timeouts"`
}

type Services struct {
	Flows          []ClientFlows `json:"flows"`
	FlowRate       float64       `json:"flowRate"`
	CTDrops        int64         `json:"ctDrops"`
	EarlyDrops     int64         `json:"earlyDrops"`
	InsertFailed   int64         `json:"insertFailed"`
	Connections    int64         `json:"connections"`
	Limit          int64         `json:"limit"`
	Gateway        string        `json:"gateway"`
	WANIP          string        `json:"wanIP"`
	PoolFree       int           `json:"poolFree"`
	PoolSize       int           `json:"poolSize"`
	LeaseExpiry    int64         `json:"leaseExpiry"`
	CacheSize      int           `json:"cacheSize"`
	CacheLimit     int           `json:"cacheLimit"`
	Evictions      uint64        `json:"evictions"`
	DNSRequests    int           `json:"dnsRequests"`
	DNSFailed      int           `json:"dnsFailed"`
	DNSStale       int           `json:"dnsStale"`
	DNSP95         float64       `json:"dnsP95"`
	DNSP99         float64       `json:"dnsP99"`
	DNSHits        int           `json:"dnsHits"`
	DNSOverlap     int           `json:"dnsOverlap"`
	DHCPReplies    int           `json:"dhcpReplies"`
	DHCPUnassigned int           `json:"dhcpUnassigned"`
	DHCPMax        float64       `json:"dhcpMax"`
	TraceOverruns  uint64        `json:"traceOverruns"`
}

// Negative measurements signify unavailable data. Zero is a real observation.
type Point struct {
	At       int64   `json:"at"`
	RTT      float64 `json:"rtt"`
	Loss     float64 `json:"loss"`
	Jitter   float64 `json:"jitter"`
	DNS      float64 `json:"dns"`
	RX       float64 `json:"rx"`
	TX       float64 `json:"tx"`
	Drops    int64   `json:"drops"`
	Missed   int64   `json:"missed"`
	CPU      float64 `json:"cpu"`
	SoftIRQ  float64 `json:"softIRQ"`
	Memory   float64 `json:"memory"`
	CT       int64   `json:"ct"`
	FlowRate float64 `json:"flowRate"`
	Internet int     `json:"internet"` // 1 success, 0 no response, -1 not measured
}

type Snapshot struct {
	At           int64                `json:"at"`
	Started      int64                `json:"started"`
	Now          int64                `json:"now"`
	ActiveProbes bool                 `json:"activeProbes"`
	Primary      string               `json:"primary"`
	Checks       map[string]Check     `json:"checks"`
	Probes       map[string]Probe     `json:"probes"`
	Interfaces   map[string]Interface `json:"interfaces"`
	Host         Host                 `json:"host"`
	Services     Services             `json:"services"`
	Persistent   bool                 `json:"persistent"`
	Dropped      uint64               `json:"dropped"`
	Open         int                  `json:"open"`
	Revision     uint64               `json:"revision"`
	Days         int                  `json:"days"`
}

type Tracker struct {
	mu         sync.RWMutex
	cfg        config.Health
	current    Snapshot
	pending    map[string]int
	lastSpeed  map[string]int64
	incidents  map[string]*Incident
	latest     map[string]*Incident
	store      *storage
	hasHistory bool
	points     []Point
	dns        activity
}

func New(cfg config.Health, days int) *Tracker {
	now := time.Now().UnixMilli()
	return &Tracker{
		cfg:     cfg,
		current: Snapshot{Started: now, ActiveProbes: cfg.ActiveProbes, Days: max(1, min(days, 7)), Checks: map[string]Check{}, Probes: map[string]Probe{}, Interfaces: map[string]Interface{}},
		pending: map[string]int{}, lastSpeed: map[string]int64{}, incidents: map[string]*Incident{}, latest: map[string]*Incident{},
	}
}

// Snapshot maps and timelines are detached. Nested counter maps and CPU slices
// are immutable after publication.
func (t *Tracker) Snapshot() Snapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	v := t.current
	if t.cfg.ActiveProbes && len(t.cfg.Targets) > 0 {
		v.Primary = t.cfg.Targets[0]
	}
	v.Now = time.Now().UnixMilli()
	v.Checks = maps.Clone(v.Checks)
	v.Probes = maps.Clone(v.Probes)
	v.Interfaces = maps.Clone(v.Interfaces)
	if t.store != nil {
		v.Dropped = t.store.dropped.Load()
		v.Persistent = !t.store.failed.Load()
	}
	for _, inc := range t.latest {
		if inc.Status == "open" {
			v.Open++
		}
	}
	return v
}

func (t *Tracker) Incidents() []Incident {
	t.mu.RLock()
	result := make([]Incident, 0, len(t.incidents))
	for _, inc := range t.incidents {
		v := *inc
		v.Evidence = nil // requested only when the detail drawer is open
		v.Timeline = slices.Clone(v.Timeline)
		result = append(result, v)
	}
	t.mu.RUnlock()
	slices.SortFunc(result, func(a, b Incident) int {
		if a.Status == "open" && b.Status != "open" {
			return -1
		}
		if b.Status == "open" && a.Status != "open" {
			return 1
		}
		if a.Last > b.Last {
			return -1
		}
		if a.Last < b.Last {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return result
}

func (t *Tracker) Incident(id string) (Incident, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	inc := t.incidents[id]
	if inc == nil {
		return Incident{}, false
	}
	v := *inc
	v.Timeline = slices.Clone(inc.Timeline)
	v.Evidence = slices.Clone(inc.Evidence)
	return v, true
}

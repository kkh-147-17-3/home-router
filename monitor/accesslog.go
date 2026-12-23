package monitor

import (
	"fmt"
	"home-router/internal/history"
	"sync"
	"sync/atomic"
	"time"
)

type AccessEntry struct {
	history.Event
	Kind          string    `json:"kind"`
	SourcePort    int       `json:"sourcePort"`
	SharedProxy   bool      `json:"sharedProxy,omitempty"`
	PeerIP        string    `json:"peerIp,omitempty"`
	Service       string    `json:"service,omitempty"`
	Timestamp     time.Time `json:"timestamp"`
	SourceIP      string    `json:"sourceIp"`
	Country       string    `json:"country,omitempty"`
	CountryCode   string    `json:"countryCode,omitempty"`
	Org           string    `json:"org,omitempty"`
	DestIP        string    `json:"destIp,omitempty"`
	DestPort      int       `json:"destPort"`
	PortName      string    `json:"portName,omitempty"`
	Protocol      string    `json:"protocol"`
	Host          string    `json:"host,omitempty"`     // TLS SNI 또는 HTTP Host 헤더 (목적지 도메인)
	URL           string    `json:"url,omitempty"`      // 평문 HTTP 요청 경로 (METHOD path)
	ViaProxy      string    `json:"viaProxy,omitempty"` // 프록시 경유 시 엣지 IP (예: Cloudflare). SourceIP는 원본 클라이언트
	Action        string    `json:"action"`
	VerdictSource string    `json:"verdictSource,omitempty"`
	Reason        string    `json:"reason"`

	TCPConfirmedAt     *time.Time `json:"tcpConfirmedAt,omitempty"`
	SSHAuthenticatedAt *time.Time `json:"sshAuthenticatedAt,omitempty"`
	localInput         bool
	initialSYN         bool
}

type AccessLog struct {
	entries       []AccessEntry
	pos           int
	count         int
	maxSize       int
	mu            sync.Mutex
	serviceMu     sync.RWMutex
	services      map[string]string
	running       atomic.Bool
	tracing       atomic.Bool
	inspection    atomic.Bool
	sshJournal    atomic.Bool
	Store         *history.Store
	Dropped       atomic.Uint64
	TraceOverruns atomic.Uint64
	subscribers   map[chan AccessEntry]struct{}
	subMu         sync.RWMutex
}

func NewAccessLog(maxSize int) *AccessLog {
	if maxSize <= 0 {
		maxSize = 10000
	}
	return &AccessLog{
		entries:     make([]AccessEntry, maxSize),
		maxSize:     maxSize,
		subscribers: make(map[chan AccessEntry]struct{}),
	}
}

func (a *AccessLog) Add(entry AccessEntry) {
	if entry.Kind == "wan" {
		a.serviceMu.RLock()
		entry.Service = a.services[fmt.Sprintf("%s/%s/%d", entry.Protocol, entry.DestIP, entry.DestPort)]
		a.serviceMu.RUnlock()
	}
	if entry.ID == "" {
		entry.Event = history.NewEvent()
	}
	a.Store.Append(entry.Kind, entry.Timestamp, entry)
	a.mu.Lock()
	a.entries[a.pos] = entry
	a.pos = (a.pos + 1) % a.maxSize
	if a.count < a.maxSize {
		a.count++
	}
	a.mu.Unlock()

	a.subMu.RLock()
	for ch := range a.subscribers {
		select {
		case ch <- entry:
		default:
			a.Dropped.Add(1)
		}
	}
	a.subMu.RUnlock()
}

func (a *AccessLog) Subscribe() chan AccessEntry {
	ch := make(chan AccessEntry, 64)
	a.subMu.Lock()
	a.subscribers[ch] = struct{}{}
	a.subMu.Unlock()
	return ch
}

func (a *AccessLog) Unsubscribe(ch chan AccessEntry) {
	a.subMu.Lock()
	delete(a.subscribers, ch)
	a.subMu.Unlock()
	close(ch)
}

func (a *AccessLog) Recent(n int) []AccessEntry {
	a.mu.Lock()
	defer a.mu.Unlock()

	if n > a.count {
		n = a.count
	}
	if n == 0 {
		return nil
	}

	result := make([]AccessEntry, n)
	for i := 0; i < n; i++ {
		idx := (a.pos - 1 - i + a.maxSize) % a.maxSize
		result[i] = a.entries[idx]
	}
	return result
}

// Filter returns recent entries matching optional filters.
func (a *AccessLog) Filter(n int, sourceIP string, destPort int) []AccessEntry {
	return a.Search(history.Filter{Limit: n, Source: sourceIP, Port: destPort})
}

// Search keeps the same filters when persistent history is unavailable.
func (a *AccessLog) Search(f history.Filter) []AccessEntry {
	result := []AccessEntry{}
	if f.Limit <= 0 {
		return result
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := 0; i < a.count; i++ {
		e := a.entries[(a.pos-1-i+a.maxSize)%a.maxSize]
		if f.Cursor != "" {
			if e.ID == f.Cursor {
				f.Cursor = ""
			}
			continue
		}
		ts := e.Timestamp.UnixMilli()
		if f.Kind != "" && e.Kind != f.Kind || f.Country != "" && e.CountryCode != f.Country ||
			f.From != 0 && ts < f.From || f.To != 0 && ts > f.To || f.Source != "" && e.SourceIP != f.Source ||
			f.Port != 0 && e.DestPort != f.Port || f.Protocol != `` && e.Protocol != f.Protocol {
			continue
		}
		result = append(result, e)
		if len(result) == f.Limit {
			break
		}
	}
	return result
}

type TopItem struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type AccessStats struct {
	TotalEvents    int         `json:"totalEvents"`
	UniqueSourceIP int         `json:"uniqueSourceIps"`
	TopSourceIPs   []TopItem   `json:"topSourceIps"`
	TopPorts       []TopItem   `json:"topPorts"`
	Hourly         map[int]int `json:"hourly"`
}

func (a *AccessLog) Stats() AccessStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	sourceIPs := make(map[string]int)
	ports := make(map[string]int)
	hourly := make(map[int]int)

	now := time.Now()
	dayAgo := now.Add(-24 * time.Hour)
	total := 0

	for i := 0; i < a.count; i++ {
		idx := (a.pos - 1 - i + a.maxSize) % a.maxSize
		entry := a.entries[idx]
		if entry.Kind == "request" || entry.Timestamp.Before(dayAgo) {
			continue
		}
		total++
		sourceIPs[entry.SourceIP]++
		ports[fmt.Sprintf("%d/%s", entry.DestPort, entry.Protocol)]++
		hourly[entry.Timestamp.Hour()]++
	}

	return AccessStats{
		TotalEvents:    total,
		UniqueSourceIP: len(sourceIPs),
		TopSourceIPs:   topNItems(sourceIPs, 10),
		TopPorts:       topNItems(ports, 10),
		Hourly:         hourly,
	}
}

func topNItems(m map[string]int, n int) []TopItem {
	result := make([]TopItem, 0, len(m))
	for name, count := range m {
		result = append(result, TopItem{Name: name, Count: count})
	}
	for i := 0; i < len(result) && i < n; i++ {
		maxIdx := i
		for j := i + 1; j < len(result); j++ {
			if result[j].Count > result[maxIdx].Count {
				maxIdx = j
			}
		}
		result[i], result[maxIdx] = result[maxIdx], result[i]
	}
	if len(result) > n {
		result = result[:n]
	}
	return result
}

func (a *AccessLog) Running() bool    { return a.running.Load() }
func (a *AccessLog) Tracing() bool    { return a.tracing.Load() }
func (a *AccessLog) SSHJournal() bool { return a.sshJournal.Load() }
func (a *AccessLog) Inspecting() bool { return a.inspection.Load() }

// WAN FORWARD records have already undergone DNAT. Multiple external
// mappings may share a destination, so only label unambiguous targets.
func (a *AccessLog) Targets(targets []CaptureTarget) {
	lookup := map[string]string{}
	for _, t := range targets {
		k := fmt.Sprintf("%s/%s/%d", t.Protocol, t.InternalIP, t.InternalPort)
		if _, ok := lookup[k]; ok {
			lookup[k] = ""
		} else {
			lookup[k] = t.Name
		}
	}
	a.serviceMu.Lock()
	a.services = lookup
	a.serviceMu.Unlock()
}

func (a *AccessLog) HasTargets() bool {
	a.serviceMu.RLock()
	defer a.serviceMu.RUnlock()
	return len(a.services) > 0
}

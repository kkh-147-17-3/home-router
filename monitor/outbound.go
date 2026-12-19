package monitor

import (
	"context"
	"sync"
	"time"
)

// Samples contain only increases on LAN-originated flows. The initial sample
// establishes the baseline, so existing totals are never replayed as traffic.
type Outbound struct {
	OnSample func(map[string]int64)
	mu       sync.RWMutex
	sample   Sample
	previous map[flow]int64
}
type Sample struct {
	Time  int64            `json:"time"`
	Bytes map[string]int64 `json:"bytes"`
	State string           `json:"state"`
}
type flow struct {
	src, dst, proto string
	sport, dport    int
}

func (o *Outbound) Snapshot() Sample {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.sample
}
func (o *Outbound) update(rows []ConnEntry, geo *GeoIPCache, err error) {
	sample := Sample{Time: time.Now().UnixMilli(), Bytes: map[string]int64{}, State: "ok"}
	next := make(map[flow]int64, len(rows))
	bytes := map[string]int64{}
	if err != nil {
		sample.State = "unavailable"
		next = nil
	} else {
		for _, v := range rows {
			if v.BytesMissing {
				sample.State = "partial"
				continue
			}
			bytes[v.SrcIP] += 0
			key := flow{v.SrcIP, v.DstIP, v.Protocol, v.SrcPort, v.DstPort}
			next[key] = v.BytesSent
			if o.previous == nil {
				continue
			}
			delta := v.BytesSent - o.previous[key]
			if delta <= 0 {
				continue
			}
			code := geo.Lookup(v.DstIP).CountryCode
			sample.Bytes[code] += delta
			bytes[v.SrcIP] += delta
		}
	}
	if o.OnSample != nil && sample.State == "ok" && o.previous != nil {
		o.OnSample(bytes)
	}
	o.previous = next
	o.mu.Lock()
	o.sample = sample
	o.mu.Unlock()
}
func (o *Outbound) Run(ctx context.Context, subnet string, geo *GeoIPCache) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		rows, err := ReadConntrack(subnet)
		o.update(rows, geo, err)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

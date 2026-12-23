package health

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"time"
)

func round(n float64) float64 { return math.Round(n*100) / 100 }
func percent(used, total int64) float64 {
	if used < 0 || total <= 0 || used > total {
		return -1
	}
	return round(float64(used) * 100 / float64(total))
}

type Series struct {
	From      int64   `json:"from"`
	To        int64   `json:"to"`
	Interval  int64   `json:"interval"`
	Samples   []Point `json:"samples"`
	Attempts  int     `json:"attempts"`
	Successes int     `json:"successes"`
	Measured  int     `json:"measured"`
}

// Preserve short spikes on long charts by showing bucket maxima. Availability
// is computed on original observations, excluding blind spots and disabled probes.
func (t *Tracker) Series(from, to int64) Series {
	width := max(int64(5000), ((to-from+1_799_999)/1_800_000)*5000)
	out := Series{From: from, To: to, Interval: width, Samples: []Point{}}
	if from >= to {
		return out
	}
	t.mu.RLock()
	lower := sort.Search(len(t.points), func(i int) bool { return t.points[i].At >= from })
	upper := sort.Search(len(t.points), func(i int) bool { return t.points[i].At > to })
	var bucket int64 = -1
	for _, v := range t.points[lower:upper] {
		out.Measured++
		if v.Internet >= 0 {
			out.Attempts++
			out.Successes += v.Internet
		}
		k := (v.At - from) / width
		if k != bucket || width == 5000 {
			bucket = k
			out.Samples = append(out.Samples, v)
			continue
		}
		p := &out.Samples[len(out.Samples)-1]
		p.RTT = max(p.RTT, v.RTT)
		p.Loss = max(p.Loss, v.Loss)
		p.Jitter = max(p.Jitter, v.Jitter)
		p.DNS = max(p.DNS, v.DNS)
		p.RX = max(p.RX, v.RX)
		p.TX = max(p.TX, v.TX)
		if v.Drops >= 0 {
			p.Drops = max(0, p.Drops) + v.Drops
		}
		if v.Missed >= 0 {
			p.Missed = max(0, p.Missed) + v.Missed
		}
		p.CPU = max(p.CPU, v.CPU)
		p.SoftIRQ = max(p.SoftIRQ, v.SoftIRQ)
		p.Memory = max(p.Memory, v.Memory)
		p.CT = max(p.CT, v.CT)
		p.FlowRate = max(p.FlowRate, v.FlowRate)
		if v.Internet >= 0 && (p.Internet < 0 || v.Internet == 0) {
			p.Internet = v.Internet
		}
	}
	t.mu.RUnlock()
	return out
}

func (t *Tracker) sample(at int64, internet int, primary Probe) {
	for _, inc := range t.latest {
		if inc.dirty {
			t.persist(*inc)
			inc.dirty = false
		}
	}
	v := t.current
	wan := v.Interfaces["wan"]
	p := Point{At: at, Internet: internet, RTT: -1, Jitter: -1, Loss: -1, DNS: v.Services.DNSP95,
		RX: wan.RX, TX: wan.TX, Drops: -1, CPU: v.Host.CPU, SoftIRQ: v.Host.SoftIRQ, CT: v.Services.Connections,
		Memory: percent(v.Host.Memory-v.Host.Available, v.Host.Memory)}
	if v.Host.Available < 0 {
		p.Memory = -1
	}
	if primary.At > 0 {
		p.Loss = primary.Loss
		p.Jitter = primary.Jitter
		p.RTT = primary.RTT
	}
	if n, ok := wan.Delta["rx_dropped"]; ok {
		p.Drops = n
	}
	p.FlowRate = v.Services.FlowRate
	p.Missed = -1
	if n, ok := wan.Delta["rx_missed_errors"]; ok {
		p.Missed = n
	}
	if n := len(t.points); n != 0 && t.points[n-1].At >= at {
		// A backwards clock correction must not break binary search.
		cut := sort.Search(n, func(i int) bool { return t.points[i].At >= at })
		t.points = t.points[:cut]
		if t.store != nil {
			t.enqueue(record{at: at, truncate: true})
		}
		for key, c := range t.current.Checks {
			if c.At <= at {
				continue
			}
			if inc := t.latest[key]; inc != nil && inc.Status == "open" {
				t.transition(inc, max(inc.Last, c.At), "interrupted", "Clock moved backwards. Recovery time unknown.")
			}
			delete(t.current.Checks, key)
			delete(t.pending, key)
		}
		t.event(at, "system.clock", "Clock moved backwards", Warning, "System time changed. Overlapping observations discarded.")
	} else if n > 0 && v.At == 0 {
		gap := at - t.points[n-1].At
		detail := fmt.Sprintf("%.1f s between sessions. Connectivity was not observed during the gap.", float64(gap)/1000)
		if v.Host.Uptime > 0 && v.Host.Uptime*1000+1000 < gap {
			t.event(at, "system.boot", "Host restarted", Info, detail)
		} else {
			t.event(at, "collector.restart", "Monitor restarted", Info, detail)
		}
	}
	t.points = append(t.points, p)
	cutoff := at - int64(v.Days)*int64(24*time.Hour/time.Millisecond)
	for len(t.points) > 0 && t.points[0].At < cutoff {
		t.points = t.points[1:]
	}
	t.persist(p)
	t.current.At = at
}

func quantile(sorted []float64, q int) float64 {
	if len(sorted) == 0 {
		return -1
	}
	return round(sorted[(len(sorted)*q+99)/100-1])
}

// Probe statistics are per target. Round trips to different destinations,
// or TCP fallback times, must never be mixed into the ICMP jitter.
type window struct {
	target   string
	values   []float64
	timeouts []bool
}

func (w *window) add(at int64, target, method string, rtt float64, measured bool) Probe {
	if target != w.target {
		w.target = target
		w.values = nil
		w.timeouts = nil
	}
	if measured {
		if len(w.values) >= 60 {
			w.values = w.values[1:]
			w.timeouts = w.timeouts[1:]
		}
		w.values = append(w.values, rtt)
		w.timeouts = append(w.timeouts, method == "DNS timeout")
	}
	p := Probe{At: at, Target: target, Method: method, Samples: len(w.values), RTT: rtt, Loss: -1, Average: -1, Maximum: -1, P95: -1, P99: -1, Jitter: -1}
	var ok []float64
	for _, timeout := range w.timeouts {
		if timeout {
			p.Timeouts++
		}
	}
	var total, jitter float64
	for _, v := range w.values {
		if v < 0 {
			continue
		}
		if len(ok) > 0 {
			jitter += math.Abs(v - ok[len(ok)-1])
		}
		ok = append(ok, v)
		total += v
	}
	n := len(ok)
	p.Loss = percent(int64(p.Samples-n), int64(p.Samples))
	if n == 0 {
		return p
	}
	if n > 1 {
		p.Jitter = round(jitter / float64(n-1))
	}
	slices.Sort(ok)
	p.Maximum = ok[n-1]
	p.Average = round(total / float64(n))
	p.P95 = quantile(ok, 95)
	p.P99 = quantile(ok, 99)
	return p
}

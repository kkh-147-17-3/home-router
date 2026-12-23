package monitor

import (
	"math"
	"slices"
	"strings"
)

// FlowSample describes distinct LAN tuples seen in two conntrack snapshots.
// Flows that start and end between snapshots cannot be counted here.
type FlowSample struct {
	Rate    float64
	Devices []DeviceFlows
}
type DeviceFlows struct {
	IP    string
	Count int
	Rate  float64
}

func countFlows(current, previous map[flow]int64, elapsedMS int64) FlowSample {
	rate := func(n int) float64 {
		if previous == nil || elapsedMS < 1 || elapsedMS > 15000 {
			return -1
		}
		return math.Round(float64(n)*100000/float64(elapsedMS)) / 100
	}
	counts := make(map[string]struct{ active, fresh int })
	total := 0
	for k := range current {
		d := counts[k.src]
		d.active++
		if _, exists := previous[k]; !exists {
			d.fresh++
			total++
		}
		counts[k.src] = d
	}
	out := FlowSample{Rate: rate(total)}
	for ip, c := range counts {
		out.Devices = append(out.Devices, DeviceFlows{ip, c.active, rate(c.fresh)})
	}
	slices.SortFunc(out.Devices, func(a, b DeviceFlows) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.IP, b.IP)
	})
	if len(out.Devices) > 32 {
		out.Devices = slices.Clone(out.Devices[:32])
	}
	return out
}

package health

import (
	"fmt"
	"strconv"
	"strings"
)

type ClientFlows struct {
	IP    string  `json:"ip"`
	Count int     `json:"count"`
	Rate  float64 `json:"rate"`
}

// /proc/net/stat/nf_conntrack has one row per CPU. The field positions
// and the availability of counters differ across kernel builds.
func conntrackCounters(raw string) map[string]int64 {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) < 2 {
		return nil
	}
	totals := map[string]int64{}
	for i, field := range strings.Fields(lines[0]) {
		if field != "insert_failed" && field != "drop" && field != "early_drop" {
			continue
		}
		total := int64(0)
		for _, line := range lines[1:] {
			values := strings.Fields(line)
			if i >= len(values) {
				return nil
			}
			n, err := strconv.ParseInt(values[i], 16, 64)
			if err != nil || n < 0 {
				return nil
			}
			total += n
		}
		totals[field] = total
	}
	return totals
}

func (t *Tracker) conntrack(at int64, previous, current map[string]int64, app App) {
	s := &t.current.Services
	diff := func(name string) int64 {
		a, ok := current[name]
		b, was := previous[name]
		if !ok || !was {
			return -1
		}
		return delta(a, b)
	}
	s.InsertFailed = diff("insert_failed")
	s.CTDrops = diff("drop")
	s.EarlyDrops = diff("early_drop")
	if s.InsertFailed > 0 {
		t.event(at, "nat.insert", "Conntrack insert failures", Warning, fmt.Sprintf("%d failed insertions since the last sample. Compare with table utilization and drops.", s.InsertFailed))
	}
	if s.CTDrops > 0 || s.EarlyDrops > 0 {
		t.event(at, "nat.drop", "Conntrack drops", Warning, fmt.Sprintf("%d drops, %d early evictions in the last interval", max(0, s.CTDrops), max(0, s.EarlyDrops)))
	}
	s.FlowRate = -1
	s.Flows = nil
	if !app.MonitorEnabled {
		return
	}
	fresh := app.FlowAt != 0 && at-app.FlowAt < 12000 && app.FlowAt-at <= 3000
	t.check(at, "collector.conntrack", "LAN flow sampling", Warning, status(fresh), "Conntrack snapshots every three seconds", 3)
	if fresh {
		s.FlowRate = app.FlowRate
		s.Flows = app.Flows
	}
	t.threshold(at, "nat.rate", "New LAN connections", s.FlowRate, 500, "/s", 3)
}

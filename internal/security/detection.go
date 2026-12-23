package security

import (
	"encoding/json"
	"fmt"
	"home-router/internal/history"
	"net"
	"slices"
	"strconv"
)

func rawEvent(row history.Record) Event {
	var v struct {
		ID                                                                                string `json:"eventId"`
		SourceIP, CountryCode, Service, ClientIP, Domain, Device, Protocol, DestIP, Rcode string
		DestPort                                                                          int
		Blocked, SharedProxy                                                              bool
	}
	if json.Unmarshal(row.Data, &v) != nil {
		return Event{}
	}
	e := Event{ID: v.ID, At: row.Time, Kind: row.Kind, Source: "raw", Peer: v.SourceIP, Target: net.JoinHostPort(v.DestIP, strconv.Itoa(v.DestPort)), Country: v.CountryCode, SharedProxy: v.SharedProxy, Service: v.Service, Device: v.Device, Outcome: v.Protocol}
	if row.Kind == "dns" {
		e.Peer = v.ClientIP
		e.Target = v.Domain
		e.Outcome = v.Rcode
		if v.Blocked {
			e.Outcome = "blocked"
		}
	}
	return e
}
func (a *analysis) observe(row history.Record) {
	if row.Kind == "request" || row.Kind == "dns" && !a.rules["dns_anomaly"].Enabled {
		return
	}
	e := rawEvent(row)
	if e.ID == "" {
		return
	}
	if e.Kind == "dns" {
		var fail int64
		if e.Outcome == "SERVFAIL" {
			fail = 1
		}
		a.sample(e, "dns_anomaly", 1, fail)
		return
	}
	if e.Kind != "wan" || e.Service == "" {
		return
	}
	// Bound the first post-change observation to the same unique rule and endpoint.
	var id string
	if a.scan(a.tx.QueryRow(`SELECT a.id FROM security_alerts a JOIN alert_events x ON x.alert_id=a.id
 WHERE a.rule_id='port_forward_change' AND a.closed_ms IS NULL AND x.role='trigger'
 AND json_extract(x.summary,'$.after')=? AND json_extract(x.summary,'$.service')=?
 AND a.target LIKE ? AND x.observed_ms<=?
 AND NOT EXISTS (SELECT 1 FROM security_events s WHERE s.target=a.target AND s.kind='nat.forward.remove' AND s.outcome='success' AND s.observed_ms>=x.observed_ms)
 AND NOT EXISTS (SELECT 1 FROM security_events s WHERE s.kind='config.changed' AND s.observed_ms>=x.observed_ms)
 AND NOT EXISTS(SELECT 1 FROM alert_events b WHERE b.alert_id=a.id AND b.role='observation')
 ORDER BY x.observed_ms DESC LIMIT 1`, e.Target, e.Service, e.Outcome+"/%", e.At), &id) {
		a.attach(id, "observation", e)
		a.track(id, "observation", "", e.At, "", "First WAN observation · Connection unconfirmed", "", "")
	}
	r := a.rules["wan_concentration"]
	ip := net.ParseIP(e.Peer)
	if !r.Enabled || e.At < r.Effective || e.SharedProxy || ip == nil || ip.IsPrivate() || !ip.IsGlobalUnicast() {
		return
	}
	k := fmt.Sprintf("wan/%d/%s", r.Version, e.Peer)
	span := int64(r.Window) * minute
	seen := map[string]Event{}
	a.state(k, e.At, &seen)
	for service, v := range seen {
		if v.At <= e.At-span {
			delete(seen, service)
		}
	}
	_, dup := seen[e.Service]
	seen[e.Service] = e
	if !dup && len(seen) >= r.Threshold {
		proof := make([]Event, 0, len(seen))
		for _, v := range seen {
			proof = append(proof, v)
		}
		a.alert(candidate{r, "high", "wan:" + e.Peer, e.Peer, fmt.Sprintf("In %d min, %d distinct services were observed", r.Window, len(seen)), e, proof, false})
	}
	a.put(k, e.At+span, seen)
	a.wanChanged = true
}

// Compare complete 15-minute buckets with the same UTC slot on prior days.
func (a *analysis) sample(e Event, id string, total, failed int64) {
	r := a.rules[id]
	if !r.Enabled || e.Device == "" || e.At < r.Effective {
		return
	}
	const span = 15 * minute
	slot := e.At / span * span
	var added int64
	if !a.scan(a.tx.QueryRow(`INSERT INTO samples VALUES(?,?,?,?,?,1)
 ON CONFLICT(kind,device,slot) DO UPDATE SET total=total+excluded.total,
 failed=failed+excluded.failed,coverage=CASE WHEN coverage<0 THEN -1 ELSE coverage+1 END RETURNING coverage`, id, e.Device, slot, total, failed), &added) || added != 1 {
		return
	}
	prev := slot - span
	if prev < r.Effective {
		return
	}
	var baseline []float64
	var value float64
	var current bool
	rows, err := a.tx.Query("SELECT slot,total,failed,coverage FROM samples WHERE kind=? AND device=? AND slot BETWEEN ? AND ? AND (? - slot)%?=0", id, e.Device, max(prev-7*day, r.Effective), prev, prev, day)
	if err != nil {
		a.err = err
		return
	}
	for rows.Next() {
		var t, n, f, c int64
		if err = rows.Scan(&t, &n, &f, &c); err != nil {
			break
		}
		v := float64(n)
		if id == "dns_anomaly" {
			if n < 100 || c < 0 {
				continue
			}
			v = float64(f) * 100 / float64(n)
		} else if c < 270 {
			continue
		}
		if t == prev {
			value = v
			current = true
		} else {
			baseline = append(baseline, v)
		}
	}
	rows.Close()
	if err != nil {
		a.err = err
		return
	}
	if err = rows.Err(); err != nil {
		a.err = err
		return
	}
	if !current || len(baseline) < 5 {
		return
	}
	slices.Sort(baseline)
	mid := len(baseline) / 2
	median := (baseline[mid] + baseline[(len(baseline)-1)/2]) / 2
	var reason, severity string
	if id == "dns_anomaly" {
		if value-median < float64(r.Threshold) {
			return
		}
		severity = "medium"
		reason = fmt.Sprintf("DNS SERVFAIL over 15 min %.1f%% · Baseline %.1f%%", value, median)
	} else {
		if value < 3*median || value < float64(r.Threshold)*1048576 {
			return
		}
		severity = "high"
		reason = fmt.Sprintf("Estimated outbound traffic over 15 min %.1f MiB · Baseline %.1f MiB", value/1048576, median/1048576)
	}
	summary := Event{ID: uid(), Kind: "analysis." + id, Source: "audit", Device: e.Device, Target: e.Device, At: slot, Outcome: reason}
	if _, err = insertEvent(a.tx, summary); err != nil {
		a.err = err
		return
	}
	a.alert(candidate{r, severity, id + ":" + e.Device, e.Device, reason, summary, nil, false})
}

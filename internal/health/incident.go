package health

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const maxIncidents = 512
const maxTransitions = 48

func id() string {
	var v [12]byte
	rand.Read(v[:])
	return hex.EncodeToString(v[:])
}

func status(ok bool) string {
	if ok {
		return OK
	}
	return Failed
}

func (t *Tracker) observe(key, label, severity, state, detail string, strikes int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.check(time.Now().UnixMilli(), key, label, severity, state, detail, strikes)
}

// check runs under t.mu. A missing reading breaks a run of failures and
// cannot close an incident as recovered.
func (t *Tracker) check(at int64, key, label, severity, state, detail string, strikes int) {
	prev := t.current.Checks[key]
	if prev.At > at {
		return
	}
	since := prev.Since
	if prev.At == 0 || prev.Status != state && !(prev.Status == Pending && state == Failed) {
		since = at
	}
	if state == Failed {
		t.pending[key]++
		if t.pending[key] < strikes {
			state = Pending
		}
	} else {
		delete(t.pending, key)
	}
	t.current.Checks[key] = Check{Key: key, Label: label, Status: state, Severity: severity, Detail: detail, At: at, Since: since}
	inc := t.latest[key]
	if inc != nil && inc.Status == "open" {
		if state == Failed || state == Pending {
			if severity == Critical && inc.Severity != Critical {
				inc.Severity = Critical
				t.current.Revision++
				inc.appendTransition(at, "open", detail)
				t.persist(*inc)
			}
			return
		}
		if state == OK {
			inc.Duration += max(0, at-inc.Last)
			t.transition(inc, at, "recovered", detail)
		} else {
			t.transition(inc, at, "interrupted", detail)
		}
		return
	}
	if state != Failed {
		return
	}
	// Keep both down intervals in a flap. The healthy interval must not be
	// counted as downtime, and reopen only the same physical interface.
	if inc == nil || inc.restored || !strings.HasSuffix(key, ".link") || inc.Status != "recovered" || since-inc.Last > 30000 || since < inc.Last {
		inc = &Incident{ID: id(), Key: key, Label: label, Severity: severity, Start: since}
	}
	inc.Count++
	t.transition(inc, since, "open", detail)
}

func (inc *Incident) appendTransition(at int64, state, detail string) {
	if len(inc.Timeline) >= maxTransitions {
		// retain the initial observation and the newest transitions
		inc.Timeline = append(inc.Timeline[:1], inc.Timeline[3:]...)
		inc.Truncated = true
	}
	inc.Timeline = append(inc.Timeline, Transition{at, state, detail})
}

func (t *Tracker) transition(inc *Incident, at int64, state, detail string) {
	t.current.Revision++
	if len(inc.Timeline) == 0 {
		detected := max(at, t.current.Checks[inc.Key].At)
		for _, key := range []string{"lan.link", "wan.link", "wan.lease", "wan.route", "gateway", "internet", "dns.listener", "dns.local", "nat.forward", "nat.rules"} {
			c, ok := t.current.Checks[key]
			ttl := int64(16000)
			switch key {
			case "dns.local":
				ttl = 45000
			case "nat.rules":
				ttl = 90000
			case "wan.lease":
				ttl = 86400000
			}
			if ok && c.At <= detected && detected-c.At <= ttl {
				inc.Evidence = append(inc.Evidence, Evidence{key, c.Label, c.At, c.Status})
			}
		}
	}
	inc.Status = state
	inc.Last = at
	inc.dirty = false
	inc.appendTransition(at, state, detail)
	t.incidents[inc.ID] = inc
	t.latest[inc.Key] = inc
	t.persist(*inc)
	if len(t.incidents) > maxIncidents {
		t.prune(at)
	}
}

func (t *Tracker) prune(now int64) {
	cutoff := now - int64(t.current.Days)*86400000
	var closed []*Incident
	for _, v := range t.incidents {
		if v.Status == "open" {
			continue
		}
		if v.Last < cutoff {
			t.remove(v)
			continue
		}
		if len(t.incidents) > maxIncidents {
			closed = append(closed, v)
		}
	}
	if extra := len(t.incidents) - maxIncidents; extra > 0 {
		slices.SortFunc(closed, func(a, b *Incident) int { return cmp.Compare(a.Last, b.Last) })
		for _, v := range closed[:min(extra, len(closed))] {
			t.remove(v)
		}
	}
}

func (t *Tracker) remove(v *Incident) {
	t.current.Revision++
	delete(t.incidents, v.ID)
	if t.latest[v.Key] == v {
		delete(t.latest, v.Key)
	}
}

// Event records a point observation, e.g. a USB reset, without inventing
// a recovery time. Coalesce bursts so repeated driver errors remain bounded.
func (t *Tracker) Event(key, label, severity, detail string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.event(time.Now().UnixMilli(), key, label, severity, detail)
}

func (t *Tracker) event(at int64, key, label, severity, detail string) {
	inc := t.latest[key]
	interval := int64(60_000)
	if strings.HasPrefix(key, "hardware.corrected.") {
		// A noisy, unrelated Wi-Fi port must not evict the WAN history.
		interval = 3_600_000
	}
	if inc == nil || inc.restored || inc.Status != "event" || at-inc.Start >= interval || at < inc.Last {
		if inc != nil && inc.dirty {
			t.persist(*inc)
		}
		inc = &Incident{ID: id(), Key: key, Label: label, Severity: severity, Start: at}
	}
	inc.Count++
	// In a flood, persist the first and every 32nd occurrence plus a final
	// snapshot on the periodic flush.
	if inc.Count > 8 && inc.Count%32 != 0 {
		inc.Last = at
		inc.Truncated = true
		inc.dirty = true
		t.current.Revision++
		return
	}
	t.transition(inc, at, "event", detail)
}

func (t *Tracker) link(at int64, role, state, detail string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := role + ".link"
	if t.current.Checks[key].At > at {
		return
	}
	if phy := t.current.Checks[role+".negotiation"]; state == OK && phy.At > 0 && phy.At >= at-1000 && phy.At <= at+1000 && phy.At >= t.current.Checks[key].Since {
		detail = phy.Detail
	}
	t.check(at, key, strings.ToUpper(role)+" link", Critical, state, detail, 1)
	nic := t.current.Interfaces[role]
	nic.Link = state
	t.current.Interfaces[role] = nic
}

// A previous active incident has no known end after a process restart.
// Do not claim that the host was offline (or healthy) for the entire gap.
func (t *Tracker) restore(inc Incident) *Incident {
	inc.restored = true
	if inc.Status == "open" {
		inc.Status = "interrupted"
		if n := len(t.points); n > 0 {
			inc.Last = max(inc.Last, t.points[n-1].At)
		}
		inc.appendTransition(inc.Last, "interrupted", "Last observation before restart. Recovery time unknown.")
	}
	t.incidents[inc.ID] = &inc
	if last := t.latest[inc.Key]; last == nil || last.Last < inc.Last {
		t.latest[inc.Key] = &inc
	}
	return &inc
}

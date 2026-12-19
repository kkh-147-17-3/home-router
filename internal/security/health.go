package security

import (
	"crypto/sha256"
	"fmt"
	"time"
)

func (s *Store) Device(mac string) string {
	if mac == "" || s == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(s.uid + mac))
	return fmt.Sprintf("%x", sum[:10])
}
func (s *Store) Check(name string, enabled, running bool, dropped uint64) {
	if s == nil {
		return
	}
	now := s.now().UnixMilli()
	s.healthMu.Lock()
	prev := s.components[name]
	v := Component{Running: running, Enabled: enabled, LastOK: prev.LastOK, Since: prev.Since, Checked: now, Dropped: dropped}
	if running {
		v.LastOK = now
	}
	if prev.Checked == 0 || prev.Running != running || prev.Enabled != enabled {
		v.Since = now
	}
	s.components[name] = v
	s.healthMu.Unlock()
	if !enabled {
		return
	}
	if !running || prev.Checked != 0 && !prev.Running {
		outcome := "down"
		if running {
			outcome = "recovered"
		}
		s.TryRecord(Event{Kind: "collector.status", Outcome: outcome, Target: name, Count: now - v.Since})
	}
	if dropped > prev.Dropped {
		kind := "storage.gap"
		if name == "SSE" {
			kind = "stream.gap"
		}
		s.TryRecord(Event{Kind: kind, Target: name, Outcome: "gap", Count: int64(dropped - prev.Dropped)})
	}
}
func (s *Store) Health() map[string]any {
	if s == nil {
		return map[string]any{"available": false}
	}
	s.healthMu.RLock()
	defer s.healthMu.RUnlock()
	components := map[string]Component{}
	for k, v := range s.components {
		components[k] = v
	}
	return map[string]any{"available": s.down.Load() == 0, "downSince": s.down.Load(), "components": components, "lastWrite": s.lastOK.Load(), "pending": len(s.queue), "lag": s.lag.Load(), "dropped": s.dropped.Load(), "time": time.Now().UnixMilli()}
}
func (s *Store) Dropped() uint64 { return s.dropped.Load() }

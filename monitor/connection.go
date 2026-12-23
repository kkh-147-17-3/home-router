package monitor

import "time"

// Match only a recent opening SYN. Consume each tuple once, newest first,
// so subsequent samples never mark earlier retransmissions as extra logins.
func (a *AccessLog) confirmConnections(confirmed map[flow]bool, at time.Time, ssh bool) {
	if len(confirmed) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := 0; i < a.count && len(confirmed) > 0; i++ {
		e := &a.entries[(a.pos-1-i+a.maxSize)%a.maxSize]
		if e.Kind != "wan" || e.Protocol != "tcp" || !e.initialSYN || (ssh && !e.localInput) {
			continue
		}
		key := flow{e.SourceIP, e.DestIP, e.Protocol, e.SourcePort, e.DestPort}
		if !confirmed[key] {
			continue
		}
		delete(confirmed, key)
		age := at.Sub(e.Timestamp)
		if age < 0 || age > 3*time.Minute || e.Action == "DROP" || e.Action == "REJECT" {
			continue
		}
		if (ssh && e.SSHAuthenticatedAt != nil) || (!ssh && e.TCPConfirmedAt != nil) {
			continue
		}
		if ssh {
			e.SSHAuthenticatedAt = &at
		}
		if e.TCPConfirmedAt == nil || at.Before(*e.TCPConfirmedAt) {
			e.TCPConfirmedAt = &at
		}
		a.Store.UpdateWAN(e.ID, *e)
	}
}

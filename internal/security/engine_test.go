package security

import (
	"errors"
	"home-router/internal/history"
	"testing"
	"time"
)

func sampleStore(t *testing.T) *Store {
	t.Helper()
	c := testConfig(t)
	for id, r := range c.Detection {
		r.Enabled = true
		c.Detection[id] = r
	}
	s, err := Open(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
func put(t *testing.T, s *Store, e Event) Event {
	t.Helper()
	if e.ID == "" {
		e.ID = uid()
	}
	if err := s.save([]Event{e}, nil); err != nil {
		t.Fatal(err)
	}
	return e
}
func checkCount(t *testing.T, s *Store, sql string, n int) {
	t.Helper()
	var got int
	if err := s.db.QueryRow("SELECT count(*) FROM " + sql).Scan(&got); err != nil || got != n {
		t.Fatalf("%s = %d want %d: %v", sql, got, n, err)
	}
}
func TestIncident(t *testing.T) {
	s := sampleStore(t)
	start := time.Now().Add(-8 * time.Minute).UnixMilli()
	e := Event{Peer: "192.0.2.10", At: start, Kind: "auth.failure"}
	for range 4 {
		put(t, s, e)
		e.At += 1000
	}
	e.Kind = "auth.limited"
	put(t, s, e)
	checkCount(t, s, "security_alerts", 0)
	e.Kind = "auth.failure"
	put(t, s, e)
	checkCount(t, s, "security_alerts WHERE severity='high'", 1)
	e.Kind = "auth.success"
	e.At += 6 * minute
	e.Session = "session-ref"
	saved := put(t, s, e)
	put(t, s, saved)
	checkCount(t, s, "security_alerts WHERE severity='critical' AND revision=2", 1)
	checkCount(t, s, "alert_events", 6)
	checkCount(t, s, "alert_history", 2)
	var id string
	if err := s.db.QueryRow("select id from security_alerts").Scan(&id); err != nil {
		t.Fatal(err)
	}
	c := Change{Revision: 2, RequestID: "request01", Status: "expected", Reason: "verified"}
	for range 2 {
		if rev, err := s.Change(id, "user", "status", c); err != nil || rev != 3 {
			t.Fatal(rev, err)
		}
	}
	c.RequestID = "request02"
	if _, err := s.Change(id, "user", "status", c); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	checkCount(t, s, "alert_history", 3)
}
func TestOperations(t *testing.T) {
	s := sampleStore(t)
	now := time.Now().UnixMilli()
	for _, e := range []Event{
		{Kind: "nat.forward.remove", Session: "s", Target: "tcp/443", Before: "a", Outcome: "success"},
		{Kind: "nat.forward.add", Session: "s", Target: "tcp/443", After: "b", Outcome: "success"},
		{Kind: "nat.forward.add", Target: "tcp/80", Rollback: "failed"},
		{Kind: "lease.initial", Device: "known"}, {Kind: "lease.bound", Device: "known"}, {Kind: "lease.bound", Device: "new"},
		{Kind: "dns.filter", Outcome: "disabled"},
		{Kind: "storage.gap", Target: "db"},
		{Kind: "collector.status", Target: "WAN", Outcome: "down", Count: 59000},
	} {
		e.At = now
		put(t, s, e)
		now++
	}
	checkCount(t, s, "security_alerts", 5)
	for range 3 {
		for _, kind := range []string{"collector.status", "dns.reload", "ddns.update"} {
			put(t, s, Event{Kind: kind, At: now, Target: "WAN", Count: 60000, Outcome: "failure"})
		}
		now++
	}
	checkCount(t, s, "security_alerts", 8)
	checkCount(t, s, "security_alerts WHERE severity='critical'", 1)
	put(t, s, Event{At: now, Kind: "collector.status", Outcome: "recovered", Target: "WAN"})
	checkCount(t, s, "alert_history WHERE action='recovered'", 1)
}
func TestAnomalies(t *testing.T) {
	s := sampleStore(t)
	slot := time.Now().UnixMilli() / (15 * minute) * (15 * minute)
	for _, id := range []string{"dns_anomaly", "traffic_anomaly"} {
		for i := 1; i <= 6; i++ {
			v := int64(100)
			var fail int64
			if i == 1 {
				v = 200 << 20
				fail = v / 2
			}
			if _, err := s.db.Exec("INSERT INTO samples VALUES(?,?,?,?,?,300)", id, "test", slot-15*minute-int64(i-1)*day, v, fail); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(t, s, Event{Kind: "sample.outbound", At: slot, Device: "test"})
	rows := []history.Record{{Kind: "dns", Time: slot, Data: []byte(`{"eventId":"dns","device":"test"}`)}}
	for i := 0; i < 5; i++ {
		rows = append(rows, history.Record{Kind: "wan", Time: slot, Data: []byte(encode(map[string]string{"eventId": uid(), "sourceIp": "192.0.2.1", "service": string(rune('a' + i))}))})
	}
	if err := s.save(nil, &sourceBatch{"stream", 6, rows}); err != nil {
		t.Fatal(err)
	}
	checkCount(t, s, "security_alerts", 3)
}

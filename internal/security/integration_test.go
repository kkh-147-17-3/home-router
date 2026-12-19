package security

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-router/internal/history"
)

func TestStableMergedSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	raw, err := history.Open(path, 7, 16)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	var audit []Event
	for i := 0; i < 125; i++ {
		raw.Append("wan", at, Row{"eventId": fmt.Sprint("raw", i), "sourceIp": "192.0.2.9", "url": "GET /?token=secret"})
		audit = append(audit, Event{ID: fmt.Sprint("audit", i), At: at.UnixMilli(), Kind: "auth.limited"})
	}
	raw.Close()
	raw, err = history.Open(path, 7, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s, err := Open(testConfig(t), raw)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.save(audit, nil); err != nil {
		t.Fatal(err)
	}
	f := Filter{Limit: 37}
	seen := map[string]bool{}
	for {
		page, err := s.Events(f)
		if err != nil || page["partial"] != false || strings.Contains(encode(page), "secret") {
			t.Fatal(err, "incomplete or unsanitized page")
		}
		for _, e := range page["items"].([]Event) {
			if seen[e.ID] || e.ID == "new" {
				t.Fatal("unexpected", e.ID)
			}
			seen[e.ID] = true
		}
		if f.Cursor == "" {
			put(t, s, Event{ID: "new", At: at.UnixMilli(), Kind: "auth.success"})
		}
		f.Cursor = page["nextCursor"].(string)
		if f.Cursor == "" {
			break
		}
	}
	if len(seen) != 250 {
		t.Fatal(len(seen))
	}
}
func TestReplayAndBoundedQueue(t *testing.T) {
	s := sampleStore(t)
	start, err := s.Overview(24)
	if err != nil {
		t.Fatal(err)
	}
	cursor := start["streamCursor"].(string)
	events := make([]Event, 200)
	for i := range events {
		events[i] = Event{Kind: "storage.gap", ID: uid(), At: time.Now().UnixMilli(), Target: fmt.Sprint(i)}
	}
	if err = s.save(events, nil); err != nil {
		t.Fatal(err)
	}
	rows, resync, err := s.Changes(cursor)
	if err != nil || resync || len(rows) != 200 {
		t.Fatal(err, resync, len(rows))
	}
	put(t, s, Event{Kind: "storage.gap", At: time.Now().UnixMilli(), Target: "late"})
	for _, bad := range []string{cursor, "unknown.4", s.uid + ".999", s.uid + ".200x"} {
		if _, reset, e := s.Changes(bad); e != nil || !reset {
			t.Fatalf("cursor %s reset=%t err=%v", bad, reset, e)
		}
	}
	rows, resync, err = s.Changes(rows[199]["cursor"].(string))
	if err != nil || resync || len(rows) != 1 {
		t.Fatal(err, resync, len(rows))
	}
	q := &Store{now: time.Now, queue: make(chan Event, 2)}
	for range 500 {
		q.TryRecord(Event{Kind: "auth.failure"})
	}
	if q.Dropped() != 498 {
		t.Fatal(q.Dropped())
	}
}
func TestForwardObservationAndConfigDrift(t *testing.T) {
	s := sampleStore(t)
	now := time.Now().UnixMilli()
	put(t, s, Event{At: now, Kind: "config.snapshot", Fingerprint: "original"})
	put(t, s, Event{At: now, Kind: "nat.forward.add", Target: "tcp/8443", After: "10.0.0.7:443", Service: "svc", Outcome: "success", Fingerprint: "managed"})
	for _, v := range []string{"managed"} {
		put(t, s, Event{At: now, Kind: "config.snapshot", Fingerprint: v})
	}

	var rows []history.Record
	for i := 0; i < 6; i++ {
		rows = append(rows, history.Record{Time: now + 1, Kind: "wan", Data: []byte(encode(Row{"eventId": uid(), "service": "svc", "countryCode": "JP", "destIp": "10.0.0.7", "destPort": 443, "protocol": "tcp"}))})
	}
	if err := s.save(nil, &sourceBatch{"raw", 6, rows}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		put(t, s, Event{At: now + 2, Kind: "config.snapshot", Fingerprint: "manual"})
	}
	checkCount(t, s, "security_events WHERE kind='config.changed' AND outcome='unknown_actor'", 1)
	checkCount(t, s, "alert_events WHERE role='observation'", 1)
	report, err := s.Overview(24)
	if err != nil || len(report["paths"].([]Row)) != 1 || len(report["countries"].([]Row)) != 1 {
		t.Fatal(err, report)
	}
}
func TestJournalRejectsForeignDatabase(t *testing.T) {
	for _, stmt := range []string{"PRAGMA user_version=2", "CREATE TABLE unrelated(v INTEGER)"} {
		c := testConfig(t)
		db, err := sql.Open("sqlite", c.Database)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if s, err := Open(c, nil); err == nil {
			s.Close()
			t.Fatal("unexpected migration")
		}
	}
}
func TestWindowBoundaryAndMismatch(t *testing.T) {
	s := sampleStore(t)
	now := time.Now().UnixMilli()
	for _, elapsed := range []int64{5 * minute, 4 * minute, 3 * minute, 2 * minute, 0} {
		put(t, s, Event{Kind: "auth.failure", Peer: "192.0.2.2", At: now - elapsed})
	}
	put(t, s, Event{Kind: "auth.failure", Peer: "192.0.2.3", At: now})
	checkCount(t, s, "security_alerts", 0)
	put(t, s, Event{Kind: "auth.failure", Peer: "192.0.2.2", At: now + 1})
	for _, n := range []int64{10*minute - 1, 10 * minute, 12 * minute} {
		put(t, s, Event{Kind: "ddns.mismatch", At: now + n, Service: "test", Target: "192.0.2.9", Count: n})
	}
	put(t, s, Event{Kind: "ddns.update", At: now + 13*minute, Service: "test", Target: "192.0.2.9", Outcome: "success"})
	checkCount(t, s, "security_alerts", 2)
	checkCount(t, s, "alert_history WHERE action='recovered'", 1)
}

func TestReadOnlyRecoveryAndExpiredEvidence(t *testing.T) {
	s := sampleStore(t)
	wait := func(ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("journal did not transition")
	}
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	s.TryRecord(Event{Kind: "auth.failure", Peer: "192.0.2.11"})
	wait(func() bool { return s.Health()["available"] == false })
	if s.Dropped() != 1 {
		t.Fatal(s.Dropped())
	}
	if _, err := s.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.Health()["available"] == true })
	checkCount(t, s, "security_events WHERE kind='storage.gap' AND outcome='recovered'", 1)
	var id string
	if err := s.db.QueryRow("SELECT id FROM security_alerts WHERE rule_id='storage_failure'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE security_events SET observed_ms=1"); err != nil {
		t.Fatal(err)
	}
	if err := s.trim(); err != nil {
		t.Fatal(err)
	}
	d, err := s.Detail(id, 0)
	if err != nil || d["evidence"].([]Row)[0]["availability"] != "expired" || len(d["history"].([]Row)) != 1 {
		t.Fatal(err, d)
	}
}
func TestConcurrentClose(t *testing.T) {
	s := sampleStore(t)
	put(t, s, Event{Kind: "storage.gap", At: time.Now().UnixMilli()})
	var id string
	if err := s.db.QueryRow("SELECT id FROM security_alerts").Scan(&id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for _, status := range []string{"resolved", "expected"} {
		go func() {
			_, err := s.Change(id, "actor", "status", Change{RequestID: "request-" + status, Revision: 1, Status: status, Reason: "reviewed"})
			done <- err
		}()
	}
	a, b := <-done, <-done
	if !(a == nil && b == ErrConflict || b == nil && a == ErrConflict) {
		t.Fatal(a, b)
	}
	checkCount(t, s, "alert_history WHERE action='status'", 1)
}
func TestTransactionReplayAfterRollback(t *testing.T) {
	s := sampleStore(t)
	e := Event{Kind: "storage.gap", ID: uid(), At: time.Now().UnixMilli()}
	if err := s.save([]Event{e, {}}, nil); err == nil {
		t.Fatal("accepted incomplete event")
	}
	checkCount(t, s, "security_events", 0)
	checkCount(t, s, "alert_history", 0)
	for range 2 {
		put(t, s, e)
	}
	checkCount(t, s, "security_alerts", 1)
	checkCount(t, s, "alert_history", 1)
	checkCount(t, s, "security_stats_hourly WHERE value=1", 1)
}
func BenchmarkAuditQueue(b *testing.B) {
	s := &Store{now: time.Now, queue: make(chan Event, 512)}
	b.ReportAllocs()
	for b.Loop() {
		s.TryRecord(Event{Kind: "auth.success", Peer: "192.0.2.1"})
		<-s.queue
	}
}

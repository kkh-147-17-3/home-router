package history

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRestartAndGroups(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.db")
	s, err := Open(p, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first := ""
	for i, code := range []string{"US", "JP", "JP", "??", "XX"} {
		e := NewEvent()
		if i == 0 {
			first = e.ID
		}
		s.Append("wan", now, map[string]any{"eventId": e.ID, "countryCode": code, "sourceIp": "test", "protocol": "tcp", "destPort": 80 + i})
	}
	s.Append("request", now, map[string]string{"countryCode": "JP"})
	s.Close()
	s, err = Open(p, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := Filter{Kind: "wan", From: now.Add(-time.Hour).UnixMilli(), To: now.UnixMilli(), Limit: 100}
	groups, err := s.Groups(f)
	if err != nil || len(groups) != 4 || groups[0].Count != 2 {
		t.Fatal(err, groups)
	}
	if replay, ok := s.Replay(first, false); !ok || len(replay) != 5 {
		t.Fatalf("replay: %d %t", len(replay), ok)
	}
	if _, ok := s.Replay("absent", false); ok {
		t.Fatal("stale cursor")
	}
	f.Country = "JP"
	rows, err := s.List(f)
	if err != nil || len(rows) != 2 {
		t.Fatal(err, rows)
	}
	f.Port = 81
	rows, err = s.List(f)
	if err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
}

func TestWindowsMatchDrillDown(t *testing.T) {
	file := filepath.Join(t.TempDir(), "events.db")
	s, err := Open(file, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, hours := range []int{0, 2, 36, 170} {
		for _, proto := range []string{"tcp", "udp"} {
			s.Append("wan", now.Add(-time.Duration(hours)*time.Hour), map[string]any{"eventId": NewEvent().ID, "countryCode": "JP", "sourceIp": i, "protocol": proto, "destPort": 443})
		}
	}
	s.Close()
	s, err = Open(file, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, hours := range []int{1, 24, 168} {
		f := Filter{Kind: "wan", From: now.Add(-time.Duration(hours) * time.Hour).UnixMilli(), To: now.UnixMilli(), Limit: 20}
		totals, err := s.Groups(f)
		if err != nil || len(totals) != 1 || totals[0].Count != 2*(i+1) || totals[0].Unique != i+1 {
			t.Fatal(totals, err)
		}
		f.Country = "JP"
		parts, err := s.Groups(f)
		if err != nil || len(parts) != 2 {
			t.Fatal(parts, err)
		}
		for _, part := range parts {
			f.Port = part.Port
			f.Protocol = part.Protocol
			rows, err := s.List(f)
			if err != nil || len(rows) != part.Count || len(rows) != i+1 {
				t.Fatal(part, err)
			}
		}
	}
}

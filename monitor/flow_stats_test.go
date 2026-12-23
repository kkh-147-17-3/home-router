package monitor

import "testing"

func TestCountFlowChanges(t *testing.T) {
	a, b, c := flow{src: "192.0.2.1"}, flow{src: "192.0.2.1", sport: 2}, flow{src: "192.0.2.2"}
	m := map[flow]int64{a: 10, b: 0, c: -1}
	if s := countFlows(m, nil, 1000); s.Rate != -1 || s.Devices[0].Rate != -1 {
		t.Fatal(s)
	}
	s := countFlows(m, map[flow]int64{a: 10}, 2000)
	if s.Rate != 1 || len(s.Devices) != 2 || s.Devices[0].Count != 2 || s.Devices[0].Rate != 0.5 || s.Devices[1].Rate != 0.5 {
		t.Fatal(s)
	}
	if stale := countFlows(m, m, 30000); stale.Rate != -1 {
		t.Fatal(stale)
	}
	if same := countFlows(m, m, 3000); same.Rate != 0 {
		t.Fatal(same)
	}
}

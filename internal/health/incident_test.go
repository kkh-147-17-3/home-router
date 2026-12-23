package health

import (
	"encoding/json"
	"fmt"
	"home-router/internal/config"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func tracker(t *testing.T) *Tracker {
	t.Helper()
	c := config.DefaultHealth()
	c.Database = filepath.Join(t.TempDir(), "health.db")
	return New(c, 7)
}

func TestCarrierFlap(t *testing.T) {
	h := tracker(t)
	start := time.Now().UnixMilli() - 60000
	h.link(start-1, "wan", OK, "up")
	h.link(start, "wan", Failed, "carrier lost")
	h.link(start+400, "wan", Failed, "duplicate")
	h.link(start+2593, "wan", OK, "full")
	h.link(start+6140, "wan", Failed, "carrier lost")
	h.link(start+11593, "wan", OK, "restored")
	h.link(start+2200, "wan", Failed, "late sample")
	all := h.Incidents()
	if len(all) != 1 {
		t.Fatal(all)
	}
	v := all[0]
	if v.Status != "recovered" || v.Duration != 8046 || v.Count != 2 || v.Last-v.Start != 11593 || len(v.Timeline) != 4 || h.Snapshot().Open != 0 {
		t.Fatal(v)
	}
	// A client must not be able to mutate a tracker timeline through its copy.
	v.Timeline[0].Detail = "changed"
	if h.Incidents()[0].Timeline[0].Detail != "carrier lost" {
		t.Fatal("shared timeline")
	}
	h.link(start+45000, "wan", Failed, "another outage")
	h.link(start+46000, "lan", Failed, "different interface")
	if len(h.Incidents()) != 3 || h.Snapshot().Open != 2 {
		t.Fatal(h.Incidents())
	}
}

func TestDebounceAndUnknown(t *testing.T) {
	h := tracker(t)
	sample := func(at int64, state string) { h.check(at, "internet", "Internet", Critical, state, state, 3) }
	sample(1, Failed)
	sample(2, Failed)
	sample(3, Unknown)
	sample(4, Failed)
	sample(5, Failed)
	if len(h.Incidents()) != 0 || h.Snapshot().Checks["internet"].Status != Pending {
		t.Fatal(h.Incidents())
	}
	sample(6, Failed)
	sample(7, Failed)
	sample(8, OK)
	i := h.Incidents()[0]
	if i.Start != 4 || i.Duration != 4 || i.Count != 1 || i.Status != "recovered" {
		t.Fatal(i)
	}
	sample(10, Failed)
	sample(12, Failed)
	sample(13, Failed)
	sample(15, Unknown)
	if i := h.Incidents()[0]; i.Status != "interrupted" || i.Duration != 0 {
		t.Fatal(i)
	}
}

func TestBackfillPreservesNegotiationAndExcludesUnknownDevices(t *testing.T) {
	h := tracker(t)
	src := Sources{WAN: "enp2s0", LAN: "usb0"}
	ts := h.current.Started - 60000
	row := func(offset int64, msg string) kernelLine {
		return kernelLine{Message: "r8169 0000:02:00.0 " + msg, Micro: fmt.Sprint((ts + offset) * 1000)}
	}
	h.backfill(src, []kernelLine{
		row(11593, "enp2s0: Link is Up - 1Gbps/Full - flow control rx"),
		row(6140, "enp2s0: Link is Down"),
		row(-1, "usb0: Link is Up"), row(0, "enp2s0: Link is Down"),
		row(2593, "enp2s0: Link is Up - 1Gbps/Full - flow control rx/tx"),
		row(15000, "wlan0: Link is Down"), row(20000, "usb0: Link is Down"),
		row(61000, "usb0: Link is Up"),
	})
	rows := h.Incidents()
	if len(rows) != 1 || !rows[0].Imported || rows[0].Duration != 8046 || !strings.Contains(rows[0].Timeline[1].Detail, "rx/tx") || !strings.HasSuffix(rows[0].Timeline[3].Detail, "rx") {
		t.Fatal(rows)
	}
	if len(h.Snapshot().Checks) != 0 {
		t.Fatal("old kernel history became current state")
	}
	h.kernel(src, row(22000, "usb 2-1: USB disconnect, device number 7 secret=private"))
	b, _ := json.Marshal(h.Incidents())
	if strings.Contains(string(b), "secret") || !strings.Contains(string(b), "usb.disconnect") {
		t.Fatal(string(b))
	}
}

func TestSQLiteRecoveryAndClockGap(t *testing.T) {
	h := tracker(t)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UnixMilli() - 60000
	h.link(at, "wan", Failed, "offline")
	h.link(at+923, "wan", OK, "online")
	h.link(at+2000, "lan", Failed, "pending")
	h.sample(at+2500, 1, Probe{At: at, RTT: 12.34})
	h.sample(at+7500, -1, Probe{})
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h = New(h.cfg, 7)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	got := h.Incidents()
	if len(got) != 2 || got[0].Status != "interrupted" || got[1].Duration != 923 || h.Snapshot().Open != 0 {
		t.Fatal(got)
	}
	series := h.Series(at, at+10000)
	if series.Measured != 2 || series.Attempts != 1 || series.Samples[0].RTT != 12.34 || series.Samples[1].RTT != -1 {
		t.Fatal(series)
	}
}

func TestMemoryFallback(t *testing.T) {
	h := tracker(t)
	h.cfg.Database = t.TempDir()
	if err := h.Open(); err == nil {
		t.Fatal("opened directory as database")
	}
	h.Event("test", "Test", Warning, "memory")
	if h.Snapshot().Persistent || len(h.Incidents()) != 1 {
		t.Fatal("missing fallback")
	}
	_ = h.Close()
}

func TestBoundedEventsAndConcurrentReaders(t *testing.T) {
	h := tracker(t)
	base := time.Now().Add(-time.Minute).UnixMilli()
	h.link(base, "wan", Failed, "preserve open")
	for i := range 650 {
		h.event(base+int64(i), fmt.Sprint(i), "Test", Info, "ok")
	}
	if len(h.Incidents()) != maxIncidents || h.Snapshot().Open != 1 {
		t.Fatal("history not bounded")
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 80 {
				h.Query(2, false, true, false, false)
				h.Event("sample", "Test", Info, "item")
				h.Snapshot()
				h.Incidents()
				h.Series(0, 200)
			}
		})
	}
	group.Wait()
	if h.dns.rotate().n != 320 || h.latest["sample"] == nil || h.latest["sample"].Count != 320 {
		t.Fatal("concurrent event loss")
	}
	if len(h.latest["sample"].Timeline) > maxTransitions {
		t.Fatal("unbounded timeline")
	}
}

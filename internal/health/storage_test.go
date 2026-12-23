package health

import (
	"sync"
	"testing"
	"time"
)

func TestHistoryWhileSubsystemsAreActive(t *testing.T) {
	h := tracker(t)
	ready, stop := make(chan struct{}), make(chan struct{})
	var group sync.WaitGroup
	group.Go(func() {
		h.WANApplied(false)
		h.DHCP("stopped", 0)
		close(ready)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				h.Query(2, false, true, false, false)
				h.DHCP("ack", 2*time.Millisecond)
				h.Event("test", "Concurrent observation", Info, "test")
				h.Snapshot()
				h.Incidents()
			}
		}
	})
	defer func() { close(stop); group.Wait() }()
	<-ready
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	h.WANApplied(true)
	h.DHCP("listening", 0)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	again := New(h.cfg, 7)
	if err := again.Open(); err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	for _, key := range []string{"wan.apply", "dhcp.listener"} {
		if i := again.latest[key]; i == nil || i.Status != "recovered" {
			t.Fatal(key, i)
		}
	}
}

func TestHistoryAcrossRestarts(t *testing.T) {
	h := tracker(t)
	at := time.Now().Add(-time.Hour).UnixMilli()
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	for i := range 14 {
		h.event(at+int64(i), "hardware.usb", "USB", Warning, "reset")
	}
	h.link(at, "wan", Failed, "lost")
	h.sample(at+5000, -1, Probe{})
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		h = New(h.cfg, 7)
		if err := h.Open(); err != nil {
			t.Fatal(err)
		}
		inc := h.latest["wan.link"]
		if inc == nil || inc.Last != at+5000 || inc.Status != "interrupted" || len(inc.Timeline) != 2 || h.latest["hardware.usb"].Count != 14 {
			t.Fatal(h.Incidents())
		}
		h.current.Host.Uptime = 4
		h.sample(at+60000+int64(i)*10000, 1, Probe{})
		if h.latest["system.boot"] == nil {
			t.Fatal("host restart not recorded")
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClockRollbackDoesNotResurrectSamples(t *testing.T) {
	h := tracker(t)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour).UnixMilli()
	h.sample(now, 1, Probe{})
	h.sample(now+30000, 0, Probe{})
	h.link(now+30000, "wan", Failed, "lost")
	h.sample(now+5000, 1, Probe{})
	h.link(now+5500, "wan", OK, "ok")
	if h.Snapshot().Checks["wan.link"].Status != OK || h.latest["wan.link"].Status != "interrupted" {
		t.Fatal(h.Incidents())
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h = New(h.cfg, 7)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if v := h.Series(now, now+35000); v.Measured != 2 || v.Successes != 2 {
		t.Fatal(v)
	}
}

func TestEarlyEventsSurviveHistoryLoad(t *testing.T) {
	h := tracker(t)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	h.link(now-5000, "wan", Failed, "lost")
	h.link(now-1000, "wan", OK, "recovered")
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	h = New(h.cfg, 7)
	h.WANLease("retry", time.Time{})
	h.DHCP("declined", 0)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	h.link(now, "wan", Failed, "after restart")
	if h.Snapshot().Open != 2 || len(h.Incidents()) != 4 {
		t.Fatal(h.Incidents())
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	h = New(h.cfg, 7)
	if err := h.Open(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Snapshot().Open != 0 || len(h.Incidents()) != 4 {
		t.Fatal(h.Incidents())
	}
}

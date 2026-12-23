//go:build linux

package health

import (
	"context"
	"net"
	"testing"
	"time"
)

// Read-only integration check. Never change the host's interfaces or routes.
func TestLinuxLinkSubscription(t *testing.T) {
	if _, err := net.InterfaceByName("lo"); err != nil {
		t.Skip("loopback unavailable")
	}
	h := tracker(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.watchLinks(ctx, Sources{WAN: "lo", LAN: "unused"}) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("subscriber failed to stop")
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v := h.Snapshot()
		if v.Checks["collector.netlink"].Status == Failed {
			t.Skip("link subscription unavailable")
		}
		if v.Checks["wan.link"].At != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no initial loopback event")
		}
		time.Sleep(10 * time.Millisecond)
	}
	n := nic("lo", Interface{}, 0)
	if n.Link != Unknown && n.Link != h.Snapshot().Interfaces["wan"].Link {
		t.Fatal("netlink and sysfs disagree")
	}
}

func TestLinuxHostReadings(t *testing.T) {
	s := sampler{}
	h := s.host(t.TempDir())
	if h.Memory <= 0 || h.Uptime < 0 || h.Disk <= 0 || h.Kernel == "" || h.FDLimit <= 0 || h.Goroutines < 1 || h.Pause != -1 {
		t.Fatalf("unexpected host snapshot: %+v", h)
	}
	if h.CPU != -1 || h.SoftDrops != -1 {
		t.Fatal("first readings require a baseline")
	}
}

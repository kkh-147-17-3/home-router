package dhcp

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDynamicCapacity(t *testing.T) {
	p := NewPool(net.ParseIP("192.0.2.10"), net.ParseIP("192.0.2.15"), "", nil, "")
	p.reserved["192.0.2.10"] = "a"
	p.reserved["192.0.2.20"] = "b"
	future := time.Now().Add(time.Hour)
	p.Leases["a"] = IPLease{Address: net.ParseIP("192.0.2.10"), ExpiredAt: future}
	p.Leases["c"] = IPLease{Address: net.ParseIP("192.0.2.11"), ExpiredAt: future}
	p.Leases["d"] = IPLease{Address: net.ParseIP("192.0.2.12"), ExpiredAt: time.Now().Add(-time.Hour)}
	p.offers["e"] = IPLease{Address: net.ParseIP("192.0.2.13"), ExpiredAt: future}
	p.declinedAt["192.0.2.14"] = time.Now()
	p.declinedAt["192.0.2.15"] = time.Now().Add(-time.Hour)
	if free, total := p.Capacity(); free != 2 || total != 6 {
		t.Fatal(free, total)
	}
}

func TestSaveFailureSignal(t *testing.T) {
	p := NewPool(net.ParseIP("192.0.2.10"), net.ParseIP("192.0.2.15"), "", nil, "")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	p.leaseFile = filepath.Join(file, "leases.json")
	var got string
	p.Observe = func(kind string, elapsed time.Duration) { got = kind }
	p.mu.Lock()
	p.saveLeases()
	p.mu.Unlock()
	if got != "save_failed" {
		t.Fatal(got)
	}
}

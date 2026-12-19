package monitor

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/google/nftables"
	"golang.org/x/sys/unix"
	"home-router/internal/history"
)

func TestWANTraceCorrelation(t *testing.T) {
	now := time.Now()
	log := NewAccessLog(20)
	events := log.Subscribe()
	defer log.Unsubscribe(events)
	tracker := traceTracker{pending: make(map[uint32]observation), emit: log.Add, resolve: func(k ruleKey) string {
		switch k.handle {
		case 3:
			return "REJECT"
		case 4:
			return "DROP"
		}
		return "UNKNOWN"
	}}
	send := func(id uint32, table, chain string, handle uint64, kind, verdict uint32) {
		e := traceEvent{ruleKey: ruleKey{nftables.TableFamilyIPv4, table, chain, handle}, id: id, kind: kind, verdict: verdict}
		if table == traceTable && handle != 0 {
			e.network = []byte{0x45, 0, 0, 40, 0, 0, 0, 0, 64, 6, 0, 0, 192, 0, 2, 1, 192, 168, 1, 10}
			e.transport = []byte{0x40, byte(id), 1, 187}
		}
		tracker.observe(e, now)
	}
	const rule, policy = unix.NFT_TRACETYPE_RULE, unix.NFT_TRACETYPE_POLICY
	start := func(id uint32, chain string) {
		send(id, traceTable, chain, 1, rule, 0xffffffff)
		send(id, traceTable, chain, 0, rule, 0xffffffff) // implicit end of chain
		send(id, traceTable, chain, 0, policy, 1)
	}
	start(1, "forward")
	start(2, "input")
	send(1, "filter", "HR-SERVICES", 7, rule, 1)
	send(1, traceTable, "input_end", 0, policy, 1)
	send(99, "filter", "INPUT", 4, rule, 0)
	if len(events) != 0 {
		t.Fatal("unrelated or intermediate verdict emitted")
	}
	send(2, "filter", "INPUT", 3, rule, 0)
	send(1, "later", "forward", 4, rule, 0)
	send(1, traceTable, "forward_end", 0, policy, 1)
	start(3, "forward")
	send(3, traceTable, "forward_end", 0, policy, 1)
	start(4, "input")
	send(4, "filter", "INPUT", 0, policy, 0)
	start(5, "input")
	send(5, "filter", "INPUT", 123, rule, 0) // vanished rule
	start(6, "input")
	tracker.expire(now.Add(2 * time.Second))
	send(6, traceTable, "input_end", 0, policy, 1)
	start(7, "forward")
	start(7, "input")
	send(7, "filter", "INPUT", 3, rule, 0)
	want := []string{"REJECT", "DROP", "ACCEPT", "DROP", "UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN"}
	if len(events) != len(want) || log.Stats().TotalEvents != len(want) {
		t.Fatal("duplicate or missing observation", log.Recent(20))
	}
	for i, action := range want {
		e := <-events
		if e.Action != action || (e.VerdictSource == "nftrace") != (action != "UNKNOWN") || e.DestPort != 443 || e.Protocol != "tcp" || e.SourcePort != 16384+[]int{2, 1, 3, 4, 5, 6, 7, 7}[i] {
			t.Fatalf("event %d: %+v", i, e)
		}
	}
}

func TestVerdictHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	db, err := history.Open(path, 7, 16)
	if err != nil {
		t.Fatal(err)
	}
	l := NewAccessLog(8)
	l.Store = db
	l.Add(AccessEntry{Kind: "wan", Timestamp: time.Now(), Action: "REJECT", VerdictSource: "nftrace"})
	db.Close()
	db, err = history.Open(path, 7, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.List(history.Filter{Kind: "wan", To: time.Now().UnixMilli(), Limit: 2})
	if err != nil || len(rows) != 1 {
		t.Fatal(err, len(rows))
	}
	var e AccessEntry
	if err = json.Unmarshal(rows[0], &e); err != nil || e.Action != "REJECT" || e.VerdictSource != "nftrace" {
		t.Fatal(err, e)
	}
}

// Opt-in test. All firewall commands and packet sockets are confined to a
// fresh network namespace. The Go runtime retires the locked thread on exit.
func TestVerdictKernel(t *testing.T) {
	if os.Getenv("HR_TEST_NETNS") != "1" {
		t.Skip("set HR_TEST_NETNS=1 on Linux with network namespace privileges, ip, nft and iptables-nft")
	}
	runtime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		t.Fatal(err)
	}
	run := func(cmd string, args ...string) {
		if out, err := exec.Command(cmd, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %s %v", cmd, args, out, err)
		}
	}
	run("ip", "link", "set", "lo", "up")
	run("iptables", "-A", "INPUT", "-p", "udp", "--dport", "10101", "-j", "ACCEPT")
	run("iptables", "-A", "INPUT", "-p", "udp", "--dport", "10102", "-j", "DROP")
	run("iptables", "-A", "INPUT", "-p", "udp", "--dport", "10103", "-j", "REJECT")
	run("iptables", "-A", "INPUT", "-p", "udp", "--dport", "10104", "-j", "ACCEPT")
	run("iptables", "-P", "INPUT", "DROP")
	run("nft", "add table inet later")
	run("nft", "add chain inet later late { type filter hook input priority 50; }")
	run("nft", "add rule inet later late udp dport 10104 reject")

	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	g := NewGeoIPCache("", nil)
	defer g.Close()
	l := NewAccessLog(16)
	w := Watcher{wanIface: "lo", accessLog: l, geoCache: g}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	want := []string{"ACCEPT", "DROP", "REJECT", "REJECT", "DROP"}
	go func() {
		for !l.Tracing() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		for i := range want {
			_, err := sock.WriteToUDP([]byte("test"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 10101 + i})
			if err != nil {
				t.Error(err)
				cancel()
				return
			}
		}
		for l.Stats().TotalEvents < len(want) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		cancel()
	}()
	if err = w.traceWAN(ctx); err != context.Canceled {
		t.Fatalf("trace: %v; entries: %+v", err, l.Recent(16))
	}
	if got := l.Stats().TotalEvents; got != len(want) {
		t.Fatalf("%d observations", got)
	}
	for i, a := range want {
		got := l.Filter(2, "", 10101+i)
		if len(got) != 1 || got[0].Action != a || got[0].VerdictSource != "nftrace" {
			t.Fatalf("port %d: want %s got %+v", 10101+i, a, got)
		}
	}
	if exec.Command("nft", "list", "table", "ip", traceTable).Run() == nil {
		t.Fatal("trace table leaked after shutdown")
	}
	run("nft", "list", "table", "inet", "later")
}

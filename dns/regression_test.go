package dns

import (
	"context"
	"github.com/miekg/dns"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReloadKeepsSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(path, []byte("sample.test"), 0600); err != nil {
		t.Fatal(err)
	}
	b := NewBlocker([]string{path}, nil, path+".cache")
	if err := b.Reload(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if b.Reload() == nil || !b.IsBlocked("sample.test") || !b.Stats().Failed {
		t.Fatal(b.Stats())
	}
	if !NewBlocker([]string{path}, nil, path+".cache").IsBlocked("sample.test") {
		t.Fatal("missing restored snapshot")
	}
}
func TestFailureTTL(t *testing.T) {
	c := NewCache(10)
	k := cacheKey("sample.test.", dns.TypeA)
	c.Put("sample.test.", dns.TypeA, &dns.Msg{MsgHdr: dns.MsgHdr{Rcode: dns.RcodeServerFailure}})
	if d := time.Until(c.entries[k].expiresAt); d < time.Second || d > 5*time.Minute {
		t.Fatalf("failure TTL %s", d)
	}
	msg := &dns.Msg{Answer: []dns.RR{&dns.A{Hdr: dns.RR_Header{Ttl: 60}}}}
	c.Put("sample.test.", dns.TypeA, msg)
	v := c.entries[k]
	v.storedAt = time.Now().Add(-10 * time.Second)
	c.entries[k] = v
	if c.Get("Sample.test.", dns.TypeA).Answer[0].Header().Ttl != 50 {
		t.Error("age not applied")
	}
	v.expiresAt = time.Now().Add(-6 * time.Minute)
	c.entries[k] = v
	if c.GetStale("sample.test.", dns.TypeA, 5*time.Minute) != nil {
		t.Error("stale beyond deadline")
	}
}

func TestSourcePrivacy(t *testing.T) {
	b := Blocker{sources: []string{"https://u:password@example.test/secret?token=abc", "/local/private"}}
	got := b.BlocklistSources()
	if got[0] != "https://example.test" || got[1] != "local file" {
		t.Fatal(got)
	}
}

func TestPortInUse(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := NewServer(ln.Addr().String(), nil, nil, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.Run(ctx) == nil || s.Ready() {
		t.Fatal("unavailable server reported ready")
	}
}

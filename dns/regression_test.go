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

func TestCacheableQueryRules(t *testing.T) {
	plain := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	if !isCacheableQuery(plain) {
		t.Fatal("expected plain query to be cacheable")
	}

	plainEDNS := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	plainEDNS.SetEdns0(1232, false)
	if !isCacheableQuery(plainEDNS) {
		t.Fatal("expected plain EDNS0 (DO=0, no options) query to be cacheable")
	}

	doEDNS := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	doEDNS.SetEdns0(1232, true)
	if isCacheableQuery(doEDNS) {
		t.Fatal("expected DO=1 query not to be cacheable")
	}

	optEDNS := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	optEDNS.SetEdns0(1232, false)
	optEDNS.IsEdns0().Option = append(optEDNS.IsEdns0().Option, &dns.EDNS0_SUBNET{
		Code:          dns.EDNS0SUBNET,
		Family:        1,
		SourceNetmask: 24,
		Address:       net.IPv4(192, 0, 2, 0),
	})
	if isCacheableQuery(optEDNS) {
		t.Fatal("expected EDNS0 query with options not to be cacheable")
	}

	cdQuery := new(dns.Msg).SetQuestion("example.com.", dns.TypeA)
	cdQuery.CheckingDisabled = true
	if isCacheableQuery(cdQuery) {
		t.Fatal("expected CD=1 query not to be cacheable")
	}
}

func TestCacheStripsOPTAndAdaptsUDPSize(t *testing.T) {
	c := NewCache(10)
	up := &dns.Msg{
		MsgHdr: dns.MsgHdr{Response: true, Rcode: dns.RcodeSuccess},
	}
	up.SetQuestion("big.example.", dns.TypeA)
	for i := byte(1); i <= 35; i++ {
		up.Answer = append(up.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: "big.example.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.IPv4(192, 0, 2, i),
		})
	}
	up.SetEdns0(1232, false)
	c.Put("big.example.", dns.TypeA, up)

	cached := c.Get("big.example.", dns.TypeA)
	if cached == nil || cached.IsEdns0() != nil {
		t.Fatal("expected cached entry without stored OPT record")
	}

	logs := NewQueryLog(5)
	s := NewServer("", nil, NewBlocker(nil, nil), c, logs)

	// Non-EDNS0 UDP client should receive TC=1 without OPT when response > 512 bytes.
	wSmall := new(filterWriter)
	s.handleQuery(wSmall, new(dns.Msg).SetQuestion("big.example.", dns.TypeA))
	if !wSmall.msg.Truncated || wSmall.msg.IsEdns0() != nil || len(wSmall.msg.Answer) != 0 {
		t.Fatalf("expected truncated non-EDNS0 response, got truncated=%v opt=%v answers=%d",
			wSmall.msg.Truncated, wSmall.msg.IsEdns0(), len(wSmall.msg.Answer))
	}

	// Plain EDNS0 UDP client (1232B) should receive the full cached answer + OPT.
	wEDNS := new(filterWriter)
	qEDNS := new(dns.Msg).SetQuestion("big.example.", dns.TypeA)
	qEDNS.SetEdns0(1232, false)
	s.handleQuery(wEDNS, qEDNS)
	if wEDNS.msg.Truncated || wEDNS.msg.IsEdns0() == nil || len(wEDNS.msg.Answer) != 35 {
		t.Fatalf("expected full EDNS0 cached response, got truncated=%v opt=%v answers=%d",
			wEDNS.msg.Truncated, wEDNS.msg.IsEdns0(), len(wEDNS.msg.Answer))
	}
	if !logs.Recent(1)[0].Cached {
		t.Fatal("expected EDNS0 query to hit cache")
	}
}

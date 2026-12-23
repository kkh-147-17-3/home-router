package dns

import (
	"fmt"
	"testing"

	"github.com/miekg/dns"
)

func TestInflightOverlapBounded(t *testing.T) {
	s := new(Server)
	k := cacheKey("Domain.TEST.", dns.TypeA)
	if duplicate, ok := s.beginMiss(k); duplicate || !ok {
		t.Fatal("first query")
	}
	if duplicate, ok := s.beginMiss(cacheKey("domain.test.", dns.TypeA)); !duplicate || !ok {
		t.Fatal("overlap missing")
	}
	if duplicate, ok := s.beginMiss(cacheKey("domain.test.", dns.TypeAAAA)); duplicate || !ok {
		t.Fatal("mixed types")
	}
	for i := 0; i < 4094; i++ {
		s.beginMiss(fmt.Sprint(i))
	}
	if duplicate, ok := s.beginMiss("overflow"); duplicate || ok || len(s.inflight) != 4096 {
		t.Fatal(len(s.inflight))
	}
	s.endMiss(k)
	s.endMiss(k)
	if len(s.inflight) != 4095 {
		t.Fatal(len(s.inflight))
	}
}

func TestPassiveQueriesAndEvictions(t *testing.T) {
	cache := NewCache(1)
	logs := NewQueryLog(5)
	s := NewServer("192.0.2.1:53", nil, NewBlocker(nil, nil), cache, logs)
	var seen int
	s.Observe = func(_ float64, failed, hit, stale, overlap bool) {
		if !hit || failed || stale || overlap {
			t.Fatal("invalid passive sample")
		}
		seen++
	}
	for _, name := range []string{".", "example.test."} {
		req := new(dns.Msg).SetQuestion(name, dns.TypeSOA)
		reply := new(dns.Msg).SetReply(req)
		reply.Answer = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 60}}}
		cache.Put(name, dns.TypeSOA, reply)
		s.handleQuery(new(filterWriter), req)
	}
	if seen != 1 || len(logs.Recent(5)) != 2 || cache.Stats().Evictions != 1 {
		t.Fatal(seen, cache.Stats())
	}
}

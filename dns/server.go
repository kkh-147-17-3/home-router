package dns

import (
	"context"

	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

type Server struct {
	Observe    func(ms float64, failed, cached, stale, overlap bool)
	inflightMu sync.Mutex
	inflight   map[string]int
	Blocker    *Blocker
	Cache      *Cache
	QueryLog   *QueryLog
	ReverseDNS *ReverseDNS
	upstream   []string
	listenAddr string
	ready      atomic.Bool
}

func NewServer(listenAddr string, upstream []string, blocker *Blocker, cache *Cache, queryLog *QueryLog) *Server {
	// 업스트림 주소에 포트가 없으면 :53 추가
	upstream = append([]string(nil), upstream...)
	for i, addr := range upstream {
		if net.ParseIP(addr) != nil {
			upstream[i] = net.JoinHostPort(addr, "53")
		}
	}
	return &Server{
		Blocker:    blocker,
		Cache:      cache,
		QueryLog:   queryLog,
		ReverseDNS: NewReverseDNS(50000),
		upstream:   upstream,
		listenAddr: listenAddr,
	}
}

// Run 은 DNS 서버를 시작하고 ctx가 취소되거나 오류가 발생할 때까지 블로킹한다.
func (s *Server) Run(ctx context.Context) error {
	mux := dns.NewServeMux()
	mux.HandleFunc(".", s.handleQuery)

	udpServer := &dns.Server{
		Addr:    s.listenAddr,
		Net:     "udp",
		Handler: mux,
	}
	tcpServer := &dns.Server{
		Addr:    s.listenAddr,
		Net:     "tcp",
		Handler: mux,
	}

	pc, err := net.ListenPacket("udp4", s.listenAddr)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", s.listenAddr)
	if err != nil {
		pc.Close()
		return err
	}
	udpServer.PacketConn = pc
	tcpServer.Listener = ln
	errCh := make(chan error, 2)
	go func() { errCh <- udpServer.ActivateAndServe() }()
	go func() { errCh <- tcpServer.ActivateAndServe() }()
	s.ready.Store(true)
	select {
	case <-ctx.Done():
	case err = <-errCh:
	}
	s.ready.Store(false)
	udpServer.Shutdown()
	tcpServer.Shutdown()
	return err
}
func (s *Server) Ready() bool { return s != nil && s.ready.Load() }

func (s *Server) handleQuery(w dns.ResponseWriter, r *dns.Msg) {
	if len(r.Question) == 0 {
		return
	}

	start := time.Now()
	q := r.Question[0]
	domain := normalizeDomain(q.Name)
	qtype := dns.TypeToString[q.Qtype]

	clientIP := ""
	if addr, ok := w.RemoteAddr().(*net.UDPAddr); ok {
		clientIP = addr.IP.String()
	} else if addr, ok := w.RemoteAddr().(*net.TCPAddr); ok {
		clientIP = addr.IP.String()
	}

	entry := QueryEntry{ClientIP: clientIP, Domain: domain, QueryType: qtype}
	observe := s.Observe != nil
	// The local diagnostic probe is a root SOA query to this listener. Keep
	// it in the DNS log but exclude it from the client latency distribution.
	if observe && q.Name == "." && q.Qtype == dns.TypeSOA {
		host, _, _ := net.SplitHostPort(s.listenAddr)
		observe = clientIP == "" || clientIP != host
	}
	var msg *dns.Msg
	var overlap bool
	cacheable := isCacheableQuery(r)
	if reason := s.Blocker.BlockReason(domain); reason != "" {
		entry.BlockReason = reason
		msg = s.blockedResponse(r)
		entry.Blocked = true
	} else {
		if cacheable {
			msg = s.Cache.Get(q.Name, q.Qtype)
			entry.Cached = msg != nil
		}
		if msg == nil {
			if observe && cacheable {
				key := cacheKey(q.Name, q.Qtype)
				var tracked bool
				overlap, tracked = s.beginMiss(key)
				msg = s.forwardQuery(r)
				if tracked {
					s.endMiss(key)
				}
			} else {
				msg = s.forwardQuery(r)
			}
			if msg == nil && cacheable {
				msg = s.Cache.GetStale(q.Name, q.Qtype, 5*time.Minute)
				entry.Stale = msg != nil
			}
			if msg == nil {
				msg = new(dns.Msg)
				msg.SetRcode(r, dns.RcodeServerFailure)
			}
			if cacheable && !entry.Stale {
				s.Cache.Put(q.Name, q.Qtype, msg)
			}
		}
		s.ReverseDNS.LearnFromResponse(clientIP, msg)
	}
	msg.Id = r.Id
	msg.Question = r.Question
	if entry.Cached || entry.Stale {
		adaptCachedResponse(w, r, msg)
	}
	entry.Rcode = dns.RcodeToString[msg.Rcode]
	if err := w.WriteMsg(msg); err != nil {
		entry.Rcode = "WRITE_ERROR"
	}
	entry.Timestamp = time.Now()
	entry.ResponseTime = float64(time.Since(start).Microseconds()) / 1000
	if observe && !entry.Blocked {
		s.Observe(entry.ResponseTime, entry.Rcode == "SERVFAIL" || entry.Rcode == "WRITE_ERROR", entry.Cached, entry.Stale, overlap)
	}
	s.QueryLog.Add(entry)
}

// Only count overlapping misses for identical cache keys. A and AAAA are
// independent queries, even when they originate from the same client.
func (s *Server) beginMiss(key string) (overlap, tracked bool) {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.inflight == nil {
		s.inflight = make(map[string]int)
	}
	if len(s.inflight) >= 4096 && s.inflight[key] == 0 {
		return false, false
	}
	s.inflight[key]++
	return s.inflight[key] > 1, true
}

func (s *Server) endMiss(key string) {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	if s.inflight[key] <= 1 {
		delete(s.inflight, key)
	} else {
		s.inflight[key]--
	}
}

func (s *Server) blockedResponse(r *dns.Msg) *dns.Msg {
	msg := new(dns.Msg)
	msg.SetReply(r)
	msg.Authoritative = true

	q := r.Question[0]
	switch q.Qtype {
	case dns.TypeA:
		msg.Answer = append(msg.Answer, &dns.A{
			Hdr: dns.RR_Header{
				Name:   q.Name,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
				Ttl:    300,
			},
			A: net.IPv4(0, 0, 0, 0),
		})
	case dns.TypeAAAA:
		msg.Answer = append(msg.Answer, &dns.AAAA{
			Hdr: dns.RR_Header{
				Name:   q.Name,
				Rrtype: dns.TypeAAAA,
				Class:  dns.ClassINET,
				Ttl:    300,
			},
			AAAA: net.IPv6zero,
		})
	default:
		msg.SetRcode(r, dns.RcodeNameError)
	}

	return msg
}

func (s *Server) forwardQuery(r *dns.Msg) *dns.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := make(chan *dns.Msg, len(s.upstream))
	for _, addr := range s.upstream {
		query := r.Copy()
		go func() {
			client := &dns.Client{Timeout: 3 * time.Second}
			msg, _, err := client.ExchangeContext(ctx, query, addr)
			if err == nil && msg.Truncated {
				client.Net = "tcp"
				msg, _, err = client.ExchangeContext(ctx, query, addr)
			}
			if err != nil || msg.Truncated || msg.Rcode != dns.RcodeSuccess && msg.Rcode != dns.RcodeNameError {
				msg = nil
			}
			ch <- msg
		}()
	}
	for range s.upstream {
		if m := <-ch; m != nil {
			return m
		}
	}
	return nil
}

// isCacheableQuery reports whether r can safely share the (Name, Qtype) cache.
// Plain EDNS0 queries (version 0, DO=0, no options) are allowed so modern stub
// resolvers hit the cache without mixing DNSSEC or option-specific replies.
func isCacheableQuery(r *dns.Msg) bool {
	if len(r.Question) == 0 || r.Question[0].Qclass != dns.ClassINET || r.CheckingDisabled {
		return false
	}
	opt := r.IsEdns0()
	if opt == nil {
		return true
	}
	return opt.Version() == 0 && !opt.Do() && len(opt.Option) == 0
}

// adaptCachedResponse tailors a cached response to the requester's EDNS0 and
// UDP payload size capabilities so oversized or OPT-bearing replies never leak
// across incompatible clients.
func adaptCachedResponse(w dns.ResponseWriter, r, msg *dns.Msg) {
	reqOpt := r.IsEdns0()
	if reqOpt != nil && msg.IsEdns0() == nil {
		msg.SetEdns0(clampUDPSize(reqOpt.UDPSize()), false)
	}
	if _, isTCP := w.RemoteAddr().(*net.TCPAddr); isTCP {
		return
	}
	maxUDP := dns.MinMsgSize
	if reqOpt != nil && int(reqOpt.UDPSize()) > maxUDP {
		maxUDP = int(reqOpt.UDPSize())
	}
	if msg.Len() > maxUDP {
		msg.Answer = nil
		msg.Ns = nil
		msg.Extra = nil
		if reqOpt != nil {
			msg.SetEdns0(clampUDPSize(reqOpt.UDPSize()), false)
		}
		msg.Truncated = true
	}
}

func clampUDPSize(size uint16) uint16 {
	if size < dns.MinMsgSize {
		return dns.MinMsgSize
	}
	if size > 1232 {
		return 1232
	}
	return size
}

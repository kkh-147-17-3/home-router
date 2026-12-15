package dns

import (
	"context"

	"net"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

type Server struct {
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
	var msg *dns.Msg
	cacheable := q.Qclass == dns.ClassINET && r.IsEdns0() == nil && !r.CheckingDisabled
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
			msg = s.forwardQuery(r)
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
	entry.Rcode = dns.RcodeToString[msg.Rcode]
	if err := w.WriteMsg(msg); err != nil {
		entry.Rcode = "WRITE_ERROR"
	}
	entry.Timestamp = time.Now()
	entry.ResponseTime = float64(time.Since(start).Microseconds()) / 1000
	s.QueryLog.Add(entry)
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

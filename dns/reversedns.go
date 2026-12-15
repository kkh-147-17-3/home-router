package dns

import (
	"net"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// ReverseDNS 는 IP→도메인 역방향 매핑을 유지한다.
// DNS 응답의 A/AAAA 레코드에서 자동으로 채워진다.
type record struct {
	name    string
	expires time.Time
}
type ReverseDNS struct {
	mu      sync.Mutex
	m       map[string]record
	maxSize int
}

func NewReverseDNS(maxSize int) *ReverseDNS {
	return &ReverseDNS{m: make(map[string]record), maxSize: maxSize}
}
func (r *ReverseDNS) LearnFromResponse(client string, msg *dns.Msg) {
	if msg == nil || len(msg.Question) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rr := range msg.Answer {
		var ip net.IP
		switch v := rr.(type) {
		case *dns.A:
			ip = v.A
		case *dns.AAAA:
			ip = v.AAAA
		default:
			continue
		}
		if len(r.m) >= r.maxSize {
			for k := range r.m {
				delete(r.m, k)
				break
			}
		}
		r.m[client+"|"+ip.String()] = record{normalizeDomain(msg.Question[0].Name), time.Now().Add(time.Duration(rr.Header().Ttl) * time.Second)}
	}
}
func (r *ReverseDNS) Lookup(client, ip string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := client + "|" + ip
	v := r.m[key]
	if time.Now().Before(v.expires) {
		return v.name
	}
	delete(r.m, key)
	return ""
}

// IsPrivate 는 사설 IP인지 확인한다.
func IsPrivate(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback()
}

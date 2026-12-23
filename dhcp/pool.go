package dhcp

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"home-router/internal/config"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mdlayher/arp"
)

type IPLease struct {
	Address   net.IP
	Hostname  string
	ExpiredAt time.Time
}

// leaseRecord 는 JSON 영속화용 구조체
type leaseRecord struct {
	MAC       string    `json:"mac"`
	IP        string    `json:"ip"`
	Hostname  string    `json:"hostname,omitempty"`
	ExpiredAt time.Time `json:"expiredAt"`
}

// leaseFile 전체 구조 (임대 + 충돌 IP)
type leaseFileData struct {
	Leases      []leaseRecord `json:"leases"`
	DeclinedIPs []string      `json:"declinedIps,omitempty"`
}

type Pool struct {
	Observe      func(kind string, elapsed time.Duration)
	OnLease      func(kind, mac, ip string)
	offers       map[string]IPLease
	reserved     map[string]string
	names        map[string]string
	declinedAt   map[string]time.Time
	RangeStart   net.IP
	RangeEnd     net.IP
	Leases       map[string]IPLease
	IPToMAC      map[string]string
	DeclinedIPs  map[string]bool
	StaticLeases map[string]net.IP // MAC → 고정 IP
	leaseFile    string
	lanIface     string
	mu           sync.RWMutex
	persist      sync.Mutex
	probing      map[string]bool
}

func NewPool(rangeStart, rangeEnd net.IP, leaseFile string, staticLeases []config.StaticLeaseEntry, lanIface string) *Pool {
	p := &Pool{probing: make(map[string]bool), offers: make(map[string]IPLease), reserved: make(map[string]string), names: make(map[string]string), declinedAt: make(map[string]time.Time),
		RangeStart:   rangeStart.To4(),
		RangeEnd:     rangeEnd.To4(),
		Leases:       make(map[string]IPLease),
		IPToMAC:      make(map[string]string),
		DeclinedIPs:  make(map[string]bool),
		StaticLeases: make(map[string]net.IP),
		leaseFile:    leaseFile,
		lanIface:     lanIface,
	}

	// Static lease 등록
	for _, s := range staticLeases {
		ip := net.ParseIP(s.IP).To4()
		if ip == nil {
			log.Printf("[DHCP Pool] Invalid static lease IP: %s (%s)", s.IP, s.Name)
			continue
		}
		p.StaticLeases[s.MacAddress] = ip
		p.reserved[ip.String()] = s.MacAddress
		p.names[s.MacAddress] = s.Name
		log.Printf("[DHCP Pool] Static lease registered: %s → %s (%s)", s.MacAddress, ip, s.Name)
	}

	// 임대 파일에서 복원
	if leaseFile != "" {
		p.loadLeases()
	}

	return p
}

func (p *Pool) handleRelease(mac string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	lease, ok := p.Leases[mac]
	if !ok {
		return
	}
	ipStr := lease.Address.String()
	log.Printf("[DHCP Pool] RELEASE: MAC=%s, IP=%s → lease released", mac, ipStr)
	delete(p.Leases, mac)
	delete(p.IPToMAC, ipStr)
	if p.OnLease != nil {
		p.OnLease("release", mac, ipStr)
	}
	p.saveLeases()
}

func (p *Pool) handleDecline(mac string, requested net.IP) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if requested == nil {
		return
	}
	lease, active := p.Leases[mac]
	if !active {
		lease = p.offers[mac]
	}
	if !lease.Address.Equal(requested) || !time.Now().Before(lease.ExpiredAt) {
		return
	}
	ipStr := requested.String()
	delete(p.offers, mac)
	delete(p.Leases, mac)
	delete(p.IPToMAC, ipStr)
	p.DeclinedIPs[ipStr] = true
	p.declinedAt[ipStr] = time.Now()
	if p.Observe != nil {
		p.Observe("declined", 0)
	}
	p.saveLeases()
}

func (p *Pool) cleanExpiredLeases() {
	now := time.Now()
	for mac, lease := range p.Leases {
		if lease.ExpiredAt.Before(now) {
			log.Printf("[DHCP Pool] Removed expired lease: MAC=%s, IP=%s", mac, lease.Address)
			delete(p.Leases, mac)
			delete(p.IPToMAC, lease.Address.String())
		}
	}
}

func (p *Pool) handleClientRequest(mac, hostname string, cfg *config.Config) net.IP {
	return p.assign(mac, hostname, cfg, false, nil)
}
func (p *Pool) assign(mac, hostname string, cfg *config.Config, offer bool, requested net.IP) net.IP {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanExpiredLeases()
	if p.probing[mac] {
		return nil
	}
	now := time.Now()
	for k, v := range p.offers {
		if now.After(v.ExpiredAt) {
			delete(p.offers, k)
		}
	}
	for k, v := range p.declinedAt {
		if now.Sub(v) > 10*time.Minute {
			delete(p.declinedAt, k)
			delete(p.DeclinedIPs, k)
		}
	}
	usable := func(ip net.IP) bool {
		k := ip.String()
		if p.DeclinedIPs[k] || p.reserved[k] != "" && p.reserved[k] != mac || p.IPToMAC[k] != "" && p.IPToMAC[k] != mac {
			return false
		}
		for m, v := range p.offers {
			if m != mac && v.Address.Equal(ip) {
				return false
			}
		}
		return true
	}
	ip := p.StaticLeases[mac]
	if ip == nil {
		ip = p.Leases[mac].Address
	}
	if ip == nil {
		ip = p.offers[mac].Address
	}
	if ip == nil {
		client := p.newARPClient()
		if client != nil {
			defer client.Close()
		}
		for curr := p.RangeStart; curr != nil && bytes.Compare(curr, p.RangeEnd) <= 0; curr = GetNextIP(curr) {
			if requested != nil && !curr.Equal(requested) {
				continue
			}
			if !usable(curr) {
				continue
			}
			if client != nil {
				// Temporarily reserve this address while the network probe runs.
				p.probing[mac] = true
				p.offers[mac] = IPLease{curr, hostname, time.Now().Add(time.Minute)}
				p.mu.Unlock()
				busy := p.isIPInUse(client, curr)
				p.mu.Lock()
				delete(p.probing, mac)
				if !p.offers[mac].Address.Equal(curr) || p.StaticLeases[mac] != nil {
					return nil
				}
				delete(p.offers, mac)
				if busy || !usable(curr) {
					continue
				}
			}
			ip = curr
			break
		}
	}
	if ip == nil || !usable(ip) || requested != nil && !ip.Equal(requested) {
		return nil
	}
	if offer {
		p.offers[mac] = IPLease{ip, hostname, time.Now().Add(time.Minute)}
		return ip
	}
	delete(p.offers, mac)
	if hostname == "" {
		hostname = p.Leases[mac].Hostname
	}
	if p.OnLease != nil {
		kind := "bound"
		if p.Leases[mac].Address.Equal(ip) {
			kind = "renew"
		}
		p.OnLease(kind, mac, ip.String())
	}
	p.Leases[mac] = IPLease{ip, hostname, time.Now().Add(time.Duration(cfg.Dhcp.Server.LeaseTime) * time.Second)}
	p.IPToMAC[ip.String()] = mac
	p.saveLeases()
	return ip
}

// loadLeases 는 JSON 파일에서 임대 정보를 복원합니다.
func (p *Pool) loadLeases() {
	data, err := os.ReadFile(p.leaseFile)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("[DHCP Pool] Starting empty. Lease file not found: %s", p.leaseFile)
			return
		}
		log.Printf("[DHCP Pool] Could not read leases: %v", err)
		return
	}

	// 새 형식(leaseFileData) 시도 — 구 형식(snake_case) 호환 포함
	var fileData leaseFileData
	if err := json.Unmarshal(data, &fileData); err != nil {
		// 구 형식([]leaseRecord) 호환
		var records []leaseRecord
		if err2 := json.Unmarshal(data, &records); err2 != nil {
			log.Printf("[DHCP Pool] Could not parse leases: %v", err)
			return
		}
		fileData.Leases = records
	}

	// snake_case → camelCase 마이그레이션: expired_at이 있으면 변환 후 다시 파싱
	if len(fileData.Leases) > 0 && fileData.Leases[0].ExpiredAt.IsZero() {
		type legacyRecord struct {
			MAC       string    `json:"mac"`
			IP        string    `json:"ip"`
			Hostname  string    `json:"hostname,omitempty"`
			ExpiredAt time.Time `json:"expired_at"`
		}
		type legacyFile struct {
			Leases      []legacyRecord `json:"leases"`
			DeclinedIPs []string       `json:"declined_ips,omitempty"`
		}
		var legacy legacyFile
		if err := json.Unmarshal(data, &legacy); err == nil && len(legacy.Leases) > 0 {
			fileData.Leases = make([]leaseRecord, len(legacy.Leases))
			for i, l := range legacy.Leases {
				fileData.Leases[i] = leaseRecord{MAC: l.MAC, IP: l.IP, Hostname: l.Hostname, ExpiredAt: l.ExpiredAt}
			}
			fileData.DeclinedIPs = legacy.DeclinedIPs
			log.Printf("[DHCP Pool] Migrated legacy snake_case lease file")
		}
	}

	now := time.Now()
	restored := 0
	for _, r := range fileData.Leases {
		r.MAC = config.MAC(r.MAC)
		if r.MAC == "" || p.Leases[r.MAC].Address != nil || r.ExpiredAt.Before(now) {
			continue
		}
		ip := net.ParseIP(r.IP).To4()
		if ip == nil {
			continue
		}
		if _, isStatic := p.StaticLeases[r.MAC]; isStatic || p.reserved[ip.String()] != "" || p.IPToMAC[ip.String()] != "" || bytes.Compare(ip, p.RangeStart) < 0 || bytes.Compare(ip, p.RangeEnd) > 0 {
			continue
		}
		p.Leases[r.MAC] = IPLease{Address: ip, Hostname: r.Hostname, ExpiredAt: r.ExpiredAt}
		p.IPToMAC[ip.String()] = r.MAC
		restored++
	}

	for _, ipStr := range fileData.DeclinedIPs {
		p.DeclinedIPs[ipStr] = true
		p.declinedAt[ipStr] = time.Now()
	}

	log.Printf("[DHCP Pool] Restored %d leases, %d conflicting IPs (file: %s)", restored, len(fileData.DeclinedIPs), p.leaseFile)
}

// saveLeases 는 현재 임대 정보를 JSON 파일에 저장합니다.
// 호출 시 이미 mu.Lock이 잡혀있어야 합니다.
func (p *Pool) saveLeases() {
	if p.leaseFile == "" {
		return
	}

	// Acquire the writer lock before taking a fresh snapshot, so an older
	// concurrent request cannot overwrite a newer lease file.
	p.mu.Unlock()
	defer p.mu.Lock()
	p.persist.Lock()
	defer p.persist.Unlock()
	p.mu.RLock()
	records := make([]leaseRecord, 0, len(p.Leases))
	for mac, lease := range p.Leases {
		if _, isStatic := p.StaticLeases[mac]; isStatic {
			continue
		}
		records = append(records, leaseRecord{
			MAC:       mac,
			IP:        lease.Address.String(),
			Hostname:  lease.Hostname,
			ExpiredAt: lease.ExpiredAt,
		})
	}

	declinedIPs := make([]string, 0, len(p.DeclinedIPs))
	for ip := range p.DeclinedIPs {
		declinedIPs = append(declinedIPs, ip)
	}

	p.mu.RUnlock()
	fileData := leaseFileData{
		Leases:      records,
		DeclinedIPs: declinedIPs,
	}

	data, err := json.MarshalIndent(fileData, "", "  ")
	if err != nil {
		log.Printf("[DHCP Pool] Could not serialize leases: %v", err)
		if p.Observe != nil {
			p.Observe("save_failed", 0)
		}
		return
	}

	dir := filepath.Dir(p.leaseFile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Printf("[DHCP Pool] Could not create lease directory: %v", err)
		if p.Observe != nil {
			p.Observe("save_failed", 0)
		}
		return
	}

	f, err := os.CreateTemp(dir, "leases-*")
	if err == nil {
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Rename(f.Name(), p.leaseFile)
		}
	}
	if err != nil {
		log.Printf("[DHCP] save failed: %v", err)
		if p.Observe != nil {
			p.Observe("save_failed", 0)
		}
	}
}

func (p *Pool) newARPClient() *arp.Client {
	if p.lanIface == "" {
		return nil
	}
	iface, err := net.InterfaceByName(p.lanIface)
	if err != nil {
		log.Printf("[DHCP Pool] Could not initialize ARP client interface: %v", err)
		return nil
	}
	client, err := arp.Dial(iface)
	if err != nil {
		log.Printf("[DHCP Pool] Could not create ARP client: %v", err)
		return nil
	}
	return client
}

func (p *Pool) isIPInUse(client *arp.Client, ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	_ = client.SetDeadline(time.Now().Add(500 * time.Millisecond))
	hwAddr, err := client.Resolve(addr)
	if err != nil {
		return false
	}
	log.Printf("[DHCP Pool] ARP probe: skipping IP=%s in use by MAC=%s", ip, hwAddr)
	if p.Observe != nil {
		p.Observe("conflict", 0)
	}
	return true
}

// Capacity counts unique unavailable addresses in the dynamic range without
// iterating over the subnet. Reservations outside that range do not count.
func (p *Pool) Capacity() (int, int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	start, end := p.RangeStart.To4(), p.RangeEnd.To4()
	if start == nil || end == nil || bytes.Compare(start, end) > 0 {
		return 0, 0
	}
	total := int(binary.BigEndian.Uint32(end)-binary.BigEndian.Uint32(start)) + 1
	unavailable := map[string]bool{}
	mark := func(addr string) {
		ip := net.ParseIP(addr).To4()
		if ip != nil && bytes.Compare(ip, start) >= 0 && bytes.Compare(ip, end) <= 0 {
			unavailable[addr] = true
		}
	}
	now := time.Now()
	for ip := range p.reserved {
		mark(ip)
	}
	for ip, at := range p.declinedAt {
		if now.Sub(at) < 10*time.Minute {
			mark(ip)
		}
	}
	for _, l := range p.Leases {
		if now.Before(l.ExpiredAt) {
			mark(l.Address.String())
		}
	}
	for _, o := range p.offers {
		if now.Before(o.ExpiredAt) {
			mark(o.Address.String())
		}
	}
	return total - len(unavailable), total
}

// LeaseInfo 는 API 응답용 임대 정보 구조체
type LeaseInfo struct {
	MAC       string    `json:"mac"`
	IP        string    `json:"ip"`
	Hostname  string    `json:"hostname,omitempty"`
	ExpiredAt time.Time `json:"expiredAt"`
	Static    bool      `json:"static"`
}

// PoolInfoResponse 는 풀 설정 정보 응답 구조체
type PoolInfoResponse struct {
	RangeStart   string `json:"rangeStart"`
	RangeEnd     string `json:"rangeEnd"`
	TotalLeases  int    `json:"totalLeases"`
	StaticLeases int    `json:"staticLeases"`
	DeclinedIPs  int    `json:"declinedIps"`
}

// ActiveLeases 는 전체 임대 스냅샷을 반환합니다.
func (p *Pool) ActiveLeases() []LeaseInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()

	result := make([]LeaseInfo, 0, len(p.Leases))
	for mac, lease := range p.Leases {
		if time.Now().After(lease.ExpiredAt) {
			continue
		}
		_, isStatic := p.StaticLeases[mac]
		result = append(result, LeaseInfo{
			MAC:       mac,
			IP:        lease.Address.String(),
			Hostname:  lease.Hostname,
			ExpiredAt: lease.ExpiredAt,
			Static:    isStatic,
		})
	}
	return result
}

// PoolInfo 는 풀 범위, 카운트 정보를 반환합니다.
func (p *Pool) PoolInfo() PoolInfoResponse {
	p.mu.RLock()
	defer p.mu.RUnlock()

	n := 0
	for _, l := range p.Leases {
		if time.Now().Before(l.ExpiredAt) {
			n++
		}
	}
	return PoolInfoResponse{
		RangeStart:   p.RangeStart.String(),
		RangeEnd:     p.RangeEnd.String(),
		TotalLeases:  n,
		StaticLeases: len(p.StaticLeases),
		DeclinedIPs:  len(p.DeclinedIPs),
	}
}

// StaticLeaseList 는 정적 임대 목록을 반환합니다.
func (p *Pool) StaticLeaseList() []LeaseInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()

	result := make([]LeaseInfo, 0, len(p.StaticLeases))
	for mac, ip := range p.StaticLeases {
		result = append(result, LeaseInfo{
			MAC: mac,
			IP:  ip.String(), Hostname: p.names[mac],
			Static: true,
		})
	}
	return result
}

func (p *Pool) UpdateStatic(next *config.Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanExpiredLeases()
	for _, s := range next.Dhcp.StaticLeases {
		if owner := p.IPToMAC[s.IP]; owner != "" && owner != s.MacAddress {
			return fmt.Errorf("IP already leased")
		}
		if l, ok := p.Leases[s.MacAddress]; ok && l.Address.String() != s.IP {
			return fmt.Errorf("MAC already leased")
		}
		for mac, o := range p.offers {
			if mac != s.MacAddress && o.Address.String() == s.IP && o.ExpiredAt.After(time.Now()) {
				return fmt.Errorf("IP already offered")
			}
		}
	}
	if err := next.Save(); err != nil {
		return fmt.Errorf("settings not saved")
	}
	p.StaticLeases = map[string]net.IP{}
	p.names = map[string]string{}
	p.reserved = map[string]string{}
	for _, s := range next.Dhcp.StaticLeases {
		p.StaticLeases[s.MacAddress] = net.ParseIP(s.IP).To4()
		p.names[s.MacAddress] = s.Name
		p.reserved[s.IP] = s.MacAddress
	}
	return nil
}
func GetNextIP(ip net.IP) net.IP {
	if a, ok := netip.AddrFromSlice(ip.To4()); ok {
		return a.Next().AsSlice()
	}
	return nil
}

// Label resolves the lease at observation time instead of using a later tenant.
func (p *Pool) Label(ip string) string {
	if !p.mu.TryRLock() {
		return ""
	}
	defer p.mu.RUnlock()
	if mac := p.reserved[ip]; mac != "" {
		return p.names[mac]
	}
	if l, ok := p.Leases[p.IPToMAC[ip]]; ok && l.ExpiredAt.After(time.Now()) {
		return l.Hostname
	}
	return ""
}

func (p *Pool) DeviceMAC(ip string) string {
	if !p.mu.TryRLock() {
		return ""
	}
	defer p.mu.RUnlock()
	if mac := p.reserved[ip]; mac != "" {
		return mac
	}
	if mac := p.IPToMAC[ip]; mac != "" && p.Leases[mac].ExpiredAt.After(time.Now()) {
		return mac
	}
	return ""
}

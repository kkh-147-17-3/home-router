package config

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	"home-router/internal/adfilter"
	"io"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Config struct {
	Health   Health   `yaml:"health"`
	Security Security `yaml:"security"`
	Network  struct {
		Wan struct {
			MacAddress string `yaml:"mac_address"`
		}
		Lan struct {
			MacAddress string `yaml:"mac_address"`
			Subnet     string `yaml:"subnet"`
		}
	}

	PortForwarding []PortForwardEntry `yaml:"port_forwarding"`

	Dhcp struct {
		Server struct {
			RangeStart string `yaml:"range_start"`
			RangeEnd   string `yaml:"range_end"`
			Gateway    string `yaml:"gateway"`
			Dns        string `yaml:"dns"`
			LeaseTime  uint32 `yaml:"lease_time"`
		}
		LeaseFile    string             `yaml:"lease_file"`
		StaticLeases []StaticLeaseEntry `yaml:"static_leases"`
	}

	Dns struct {
		Enabled    bool     `yaml:"enabled"`
		Listen     string   `yaml:"listen"`
		Upstream   []string `yaml:"upstream"`
		Blocklists []string `yaml:"blocklists"`
		AdFilters  []string `yaml:"ad_filters"`
		Whitelist  []string `yaml:"whitelist"`
		CacheSize  int      `yaml:"cache_size"`
		LogSize    int      `yaml:"log_size"`
	}

	Web struct {
		Enabled      bool   `yaml:"enabled"`
		Listen       string `yaml:"listen"`
		CertFile     string `yaml:"cert_file"`
		KeyFile      string `yaml:"key_file"`
		PasswordHash string `yaml:"password_hash"`
	} `yaml:"web"`

	Ddns struct {
		Enabled      bool     `yaml:"enabled"`
		Provider     string   `yaml:"provider"`
		Domain       string   `yaml:"domain"`
		AllowedHosts []string `yaml:"allowed_hosts"`
		Token        string   `yaml:"token"`
		ZoneID       string   `yaml:"zone_id"`
		RecordID     string   `yaml:"record_id"`
		Proxied      bool     `yaml:"proxied"`
		UpdateURL    string   `yaml:"update_url"`
	} `yaml:"ddns"`

	Monitor struct {
		Enabled bool `yaml:"enabled"`
		LogSize int  `yaml:"log_size"`
		// DeepInspect: 포워딩된 서비스로 들어오는 인바운드 요청의 애플리케이션 계층
		// 정보(TLS SNI / HTTP Host·URL)를 NFLOG로 캡처해 access log에 기록.
		Database       string   `yaml:"database"`
		GeoIP          string   `yaml:"geoip_db"`
		RetentionDays  int      `yaml:"retention_days"`
		MaxMB          int      `yaml:"max_mb"`
		TrustedProxies []string `yaml:"trusted_proxies"`
		DeepInspect    bool     `yaml:"deep_inspect"`
	} `yaml:"monitor"`

	configPath string `yaml:"-"`
}

type PortForwardEntry struct {
	Name         string `yaml:"name"`
	Protocol     string `yaml:"protocol"`
	ExternalPort int    `yaml:"external_port"`
	InternalIP   string `yaml:"internal_ip"`
	InternalPort int    `yaml:"internal_port"`
}

type StaticLeaseEntry struct {
	Name       string `yaml:"name"`
	MacAddress string `yaml:"mac_address"`
	IP         string `yaml:"ip"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	c.Health = DefaultHealth()
	c.Security = DefaultSecurity()
	c.Dns.AdFilters = []string{"kakao", "naver"}
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err = decoder.Decode(&c); err != nil {
		return nil, fmt.Errorf("invalid configuration YAML or unknown field")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("expected one configuration document")
	}
	c.configPath, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = c.Validate(); err != nil {
		return nil, err
	}
	if c.Web.Enabled {
		if _, err = tls.LoadX509KeyPair(c.Web.CertFile, c.Web.KeyFile); err != nil {
			return nil, fmt.Errorf("web TLS: %w", err)
		}
	}
	return &c, nil
}
func (c *Config) Clone() *Config {
	d := *c
	d.Health.Targets = append([]string(nil), c.Health.Targets...)
	d.Health.HTTPChecks = append([]HTTPCheck(nil), c.Health.HTTPChecks...)
	d.Security.Detection = maps.Clone(c.Security.Detection)
	d.PortForwarding = append([]PortForwardEntry(nil), c.PortForwarding...)
	d.Dhcp.StaticLeases = append([]StaticLeaseEntry(nil), c.Dhcp.StaticLeases...)
	d.Dns.AdFilters = append([]string{}, c.Dns.AdFilters...)
	d.Dns.Whitelist = append([]string(nil), c.Dns.Whitelist...)
	return &d
}

func MAC(s string) string {
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 || hw[0]&1 != 0 || hw.String() == "00:00:00:00:00:00" {
		return ""
	}
	return hw.String()
}

var domainPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func Domain(s string) string {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if len(s) > 253 {
		return ""
	}
	for _, part := range strings.Split(s, ".") {
		if !domainPattern.MatchString(part) {
			return ""
		}
	}
	return s
}
func (c *Config) Validate() error {
	bad := func(what string) error { return fmt.Errorf("invalid or missing %s", what) }
	l, w := &c.Network.Lan, &c.Network.Wan
	l.MacAddress = MAC(l.MacAddress)
	w.MacAddress = MAC(w.MacAddress)
	if l.MacAddress == "" || w.MacAddress == "" || w.MacAddress == l.MacAddress {
		return bad("distinct LAN/WAN MACs")
	}
	prefix, err := netip.ParsePrefix(l.Subnet)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return bad("LAN IPv4 prefix")
	}
	valid := func(ip netip.Addr) bool {
		return ip.Is4() && ip.IsGlobalUnicast() && prefix.Contains(ip) && ip != prefix.Masked().Addr() && prefix.Contains(ip.Next())
	}
	gateway := prefix.Addr()
	d := &c.Dhcp.Server
	if !valid(gateway) || d.Gateway != gateway.String() || d.LeaseTime == 0 {
		return bad("DHCP gateway or lease_time")
	}
	host := func(s string) bool { ip, _ := netip.ParseAddr(s); return valid(ip) && ip != gateway }
	start, _ := netip.ParseAddr(d.RangeStart)
	end, _ := netip.ParseAddr(d.RangeEnd)
	if !valid(start) || !valid(end) || end.Less(start) || (!gateway.Less(start) && !end.Less(gateway)) {
		return bad("DHCP range")
	}
	bind := func(addr *string, port uint16) bool {
		if *addr == "" {
			*addr = netip.AddrPortFrom(gateway, port).String()
		}
		a, err := netip.ParseAddrPort(*addr)
		return err == nil && a.Addr() == gateway && a.Port() > 0
	}
	if c.Dns.Enabled {
		if !bind(&c.Dns.Listen, 53) || c.Dns.Listen != net.JoinHostPort(d.Gateway, "53") || len(c.Dns.Upstream) == 0 {
			return bad("LAN DNS listen or upstream")
		}
		for _, s := range c.Dns.Upstream {
			a, err := netip.ParseAddrPort(s)
			if err != nil {
				ip, e := netip.ParseAddr(s)
				if e != nil {
					return bad("upstream IP")
				}
				a = netip.AddrPortFrom(ip, 53)
			}
			if a.Port() == 0 || a.Addr() == gateway || a.Addr().IsUnspecified() {
				return bad("DNS upstream")
			}
		}
	} else if ip, e := netip.ParseAddr(d.Dns); e != nil || !ip.Is4() {
		return bad("DHCP DNS")
	}
	if c.Web.Enabled {
		if !bind(&c.Web.Listen, 8443) || c.Web.Listen == c.Dns.Listen || c.Web.CertFile == "" || c.Web.KeyFile == "" {
			return bad("web LAN address or TLS files")
		}
		if _, err := bcrypt.Cost([]byte(c.Web.PasswordHash)); err != nil {
			return bad("web.password_hash (bcrypt)")
		}
	}
	if c.Dns.CacheSize < 0 || c.Dns.LogSize < 0 || c.Monitor.LogSize < 0 || c.Dns.CacheSize > 1000000 {
		return bad("DNS cache size")
	}
	if c.Monitor.Database == "" {
		c.Monitor.Database = "/var/lib/home-router/events.db"
	}
	if c.Dhcp.LeaseFile == "" {
		c.Dhcp.LeaseFile = "/var/lib/home-router/leases.json"
	}
	dbPath, _ := filepath.Abs(c.Monitor.Database)
	leasePath, _ := filepath.Abs(c.Dhcp.LeaseFile)
	if strings.ContainsAny(c.Monitor.Database, "?#") || dbPath == c.configPath || dbPath == leasePath || c.configPath != "" && leasePath == c.configPath {
		return bad("distinct database, lease and configuration paths")
	}
	if err := c.Security.validate(dbPath, leasePath, c.configPath, c.Web.CertFile, c.Web.KeyFile, c.Monitor.GeoIP); err != nil {
		return err
	}
	if err := c.Health.validate(dbPath, leasePath, c.configPath, c.Security.Database, c.Web.CertFile, c.Web.KeyFile, c.Monitor.GeoIP); err != nil {
		return err
	}
	if c.Monitor.RetentionDays == 0 {
		c.Monitor.RetentionDays = 7
	}
	if c.Monitor.MaxMB == 0 {
		c.Monitor.MaxMB = 128
	}
	if c.Monitor.MaxMB < 8 || c.Monitor.MaxMB > 4096 || c.Monitor.RetentionDays < 1 || c.Monitor.RetentionDays > 365 || c.Dns.LogSize > 1000000 || c.Monitor.LogSize > 1000000 {
		return bad("storage limits")
	}
	if c.Monitor.DeepInspect && !c.Monitor.Enabled {
		return bad("monitor.enabled for deep inspection")
	}
	for _, v := range c.Monitor.TrustedProxies {
		if _, err := netip.ParsePrefix(v); err != nil {
			return bad("trusted proxy CIDR")
		}
	}
	seen := map[string]bool{}
	for i := range c.Dhcp.StaticLeases {
		s := &c.Dhcp.StaticLeases[i]
		s.MacAddress = MAC(s.MacAddress)
		if s.MacAddress == "" || !host(s.IP) || seen[s.IP] || seen[s.MacAddress] {
			return bad("static lease or duplicate address")
		}
		seen[s.IP] = true
		seen[s.MacAddress] = true
	}
	for _, f := range c.PortForwarding {
		key := fmt.Sprintf("%s:%d", f.Protocol, f.ExternalPort)
		if !host(f.InternalIP) || (f.Protocol != "tcp" && f.Protocol != "udp") || f.ExternalPort < 1 || f.ExternalPort > 65535 || f.InternalPort < 1 || f.InternalPort > 65535 || f.Name == "." || f.Name == ".." || strings.TrimSpace(f.Name) == "" || strings.ContainsAny(f.Name, "/\r\n") || seen["name:"+f.Name] || seen[key] {
			return bad("port forward or duplicate name/port")
		}
		seen[key] = true
		seen["name:"+f.Name] = true
	}
	var list []string
	for _, v := range c.Dns.Whitelist {
		v = Domain(v)
		if v == "" {
			return bad("DNS whitelist")
		}
		if !seen["domain:"+v] {
			seen["domain:"+v] = true
			list = append(list, v)
		}
	}
	c.Dns.Whitelist = list
	for _, id := range c.Dns.AdFilters {
		if !adfilter.Known(id) || seen["filter:"+id] {
			return bad("dns.ad_filters")
		}
		seen["filter:"+id] = true
	}
	x := c.Ddns
	if !x.Enabled {
		return nil
	}
	if Domain(x.Domain) == "" {
		return bad("DDNS domain")
	}
	switch x.Provider {
	case "cloudflare":
		if x.Token == "" || x.ZoneID == "" || x.RecordID == "" {
			return bad("Cloudflare credentials")
		}
	case "duckdns":
		if x.Token == "" {
			return bad("DuckDNS token")
		}
	case "custom":
		u, e := url.Parse(x.UpdateURL)
		if e == nil && u.Scheme == "https" && u.User == nil && u.Hostname() != "" && !strings.Contains(u.Host, "{") {
			for _, h := range x.AllowedHosts {
				if strings.EqualFold(h, u.Host) {
					return nil
				}
			}
		}
		return bad("custom HTTPS URL or allowed_hosts")
	default:
		return bad("DDNS provider")
	}
	return nil
}

// Save writes the current config to disk atomically (temp file + rename).
func (c *Config) Save() error {

	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("config marshal: %w", err)
	}

	dir := filepath.Dir(c.configPath)
	tmp, err := os.CreateTemp(dir, "config-*.yml")
	if err != nil {
		return fmt.Errorf("config temp file: %w", err)
	}
	tmpName := tmp.Name()

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("config write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("config sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("config close: %w", err)
	}

	if err := os.Rename(tmpName, c.configPath); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("config rename: %w", err)
	}

	return nil
}

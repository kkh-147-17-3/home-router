package ddns

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DDNSProvider updates a DNS record with the given IP.
type DDNSProvider interface {
	Update(ip string) error
	Name() string
}

// CloudflareProvider uses Cloudflare API v4 to update a DNS A record.
type CloudflareProvider struct {
	Token    string
	ZoneID   string
	RecordID string
	Domain   string
	Proxied  bool
}

func (c *CloudflareProvider) Name() string { return "cloudflare" }

func (c *CloudflareProvider) Update(ip string) error {
	url := fmt.Sprintf("https://api.cloudflare.com/client/v4/zones/%s/dns_records/%s", c.ZoneID, c.RecordID)

	body := map[string]interface{}{
		"type":    "A",
		"name":    c.Domain,
		"content": ip,
		"proxied": c.Proxied,
	}
	data, _ := json.Marshal(body)

	req, err := http.NewRequest("PUT", url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("invalid provider request")
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare unavailable")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Cloudflare HTTP %d", resp.StatusCode)
	}

	return nil
}

// GenericProvider uses a simple GET request with placeholder substitution.
// Supports DuckDNS and similar services.
type GenericProvider struct {
	Duck      bool
	UpdateURL string // URL template with {{ip}} and {{domain}} placeholders
	Domain    string
	Token     string
}

func (g *GenericProvider) Name() string { return "generic" }

func (g *GenericProvider) Update(ip string) error {
	target := strings.NewReplacer("{{ip}}", url.QueryEscape(ip), "{{domain}}", url.QueryEscape(g.Domain), "{{token}}", url.QueryEscape(g.Token)).Replace(g.UpdateURL)
	resp, err := httpClient.Get(target)
	if err != nil {
		return fmt.Errorf("DDNS request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("DDNS HTTP %d", resp.StatusCode)
	}
	if g.Duck {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		if err != nil || strings.TrimSpace(string(b)) != "OK" {
			return fmt.Errorf("DuckDNS rejected update")
		}
	}
	return nil
}

var httpClient = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Status holds the current DDNS state.
type Status struct {
	ChangedAt     time.Time `json:"-"`
	Enabled       bool      `json:"enabled"`
	Provider      string    `json:"provider"`
	Domain        string    `json:"domain"`
	LastSuccessIP string    `json:"lastSuccessIp"`
	LastSuccess   time.Time `json:"lastSuccess"`
	LastIP        string    `json:"lastIp"`
	LastUpdate    time.Time `json:"lastUpdate"`
	LastError     string    `json:"lastError,omitempty"`
}

// Manager manages DDNS updates.
type Manager struct {
	OnUpdate   func(provider, ip string, success bool)
	wake       chan struct{}
	serial     sync.Mutex
	generation uint64
	changedAt  time.Time
	success    time.Time
	successIP  string
	provider   DDNSProvider
	mu         sync.RWMutex
	lastIP     string
	lastTime   time.Time
	lastErr    string
	enabled    bool
	domain     string
	provName   string
}

// NewManager creates a DDNSManager from config values.
func NewManager(enabled bool, provider, domain, token, zoneID, recordID string, proxied bool, updateURL string) *Manager {
	m := &Manager{wake: make(chan struct{}, 1),
		enabled:  enabled,
		domain:   domain,
		provName: provider,
	}

	if !enabled {
		return m
	}

	switch provider {
	case "cloudflare":
		m.provider = &CloudflareProvider{
			Token:    token,
			ZoneID:   zoneID,
			RecordID: recordID,
			Domain:   domain,
			Proxied:  proxied,
		}
	case "duckdns":
		m.provider = &GenericProvider{
			Duck: true, UpdateURL: "https://www.duckdns.org/update?domains={{domain}}&token={{token}}&ip={{ip}}",
			Domain: domain,
			Token:  token,
		}
	case "custom":
		if updateURL != "" {
			m.provider = &GenericProvider{
				UpdateURL: updateURL,
				Domain:    domain,
				Token:     token,
			}
		}
	}

	return m
}

// Reconfigure updates the provider configuration.
func (m *Manager) Reconfigure(enabled bool, provider, domain, token, zoneID, recordID string, proxied bool, updateURL string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := NewManager(enabled, provider, domain, token, zoneID, recordID, proxied, updateURL)
	m.provider = next.provider
	m.enabled = enabled
	m.domain = domain
	m.provName = provider
	m.generation++
	m.changedAt = time.Now()
	m.successIP = ""
	m.lastErr = ""
	m.success = time.Time{}
	m.lastTime = time.Time{}
	m.signal()
}
func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *Manager) UpdateIP(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastIP != ip {
		m.lastIP = ip
		m.generation++
		m.changedAt = time.Now()
		m.signal()
	}
}

// Run retries failed updates without holding up the WAN lease loop.
func (m *Manager) Run(ctx context.Context) {
	var retry <-chan time.Time
	delay := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			delay = time.Minute
		case <-retry:
		}
		retry = nil
		st := m.Status()
		if !st.Enabled || st.LastIP == "" {
			continue
		}
		if err := m.ForceUpdate(); err != nil {
			retry = time.After(delay)
			delay = min(delay*2, 30*time.Minute)
		}
	}
}
func (m *Manager) ForceUpdate() error {
	m.serial.Lock()
	defer m.serial.Unlock()
	m.mu.RLock()
	p, ip, version := m.provider, m.lastIP, m.generation
	m.mu.RUnlock()
	if ip == "" || p == nil {
		return fmt.Errorf("DDNS or WAN unavailable")
	}
	err := p.Update(ip)
	m.mu.Lock()
	defer m.mu.Unlock()
	if version != m.generation {
		return fmt.Errorf("configuration changed")
	}
	m.lastTime = time.Now()
	if m.OnUpdate != nil {
		m.OnUpdate(m.provName, ip, err == nil)
	}
	if err != nil {
		m.lastErr = err.Error()
		return err
	}
	m.lastErr = ""
	m.successIP = ip
	m.success = m.lastTime
	return nil
}

// Status returns the current DDNS status.
func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return Status{ChangedAt: m.changedAt, LastSuccess: m.success, LastSuccessIP: m.successIP,
		Enabled:    m.enabled,
		Provider:   m.provName,
		Domain:     m.domain,
		LastIP:     m.lastIP,
		LastUpdate: m.lastTime,
		LastError:  m.lastErr,
	}
}

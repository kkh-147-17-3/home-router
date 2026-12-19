package dns

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"home-router/internal/adfilter"
	"home-router/internal/config"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type Blocker struct {
	OnReload  func(success, hasSnapshot bool, lastSuccess time.Time)
	domains   map[string]bool
	presets   map[string]string
	enabled   []string
	whitelist map[string]bool
	sources   []string
	mu        sync.RWMutex

	reload      sync.Mutex
	cachePath   string
	lastSuccess time.Time
	failed      bool
}

func NewBlocker(sources []string, whitelist []string, paths ...string) *Blocker {
	wl := make(map[string]bool, len(whitelist))
	for _, d := range whitelist {
		wl[normalizeDomain(d)] = true
	}

	b := &Blocker{
		domains:   make(map[string]bool),
		whitelist: wl,
		sources:   sources,
	}

	if len(paths) > 0 {
		key := sha256.Sum256([]byte(strings.Join(sources, "|")))
		b.cachePath = fmt.Sprintf("%s-%x.json", paths[0], key[:8])
		if raw, err := os.ReadFile(b.cachePath); err == nil {
			var d map[string]bool
			if json.Unmarshal(raw, &d) == nil && len(d) > 0 {
				b.domains = d
				if info, e := os.Stat(b.cachePath); e == nil {
					b.lastSuccess = info.ModTime()
				}
			}
		}
	} else {
		_ = b.Reload()
	}
	return b
}

// Built-in filters stay available before WAN startup and across failed reloads.
func (b *Blocker) SetAdFilters(ids []string) {
	presets := map[string]string{}
	for _, g := range adfilter.Groups {
		if slices.Contains(ids, g.ID) {
			for _, domain := range g.Domains {
				presets[domain] = g.ID
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.presets = presets
	b.enabled = slices.Clone(ids)
}

func (b *Blocker) IsBlocked(domain string) bool { return b.BlockReason(domain) != "" }

// BlockReason returns the matching filter ID. An explicit whitelist entry
// also exempts its subdomains, including more specific preset rules.
func (b *Blocker) BlockReason(domain string) string {
	domain = normalizeDomain(domain)
	b.mu.RLock()
	defer b.mu.RUnlock()
	reason := ""
	for {
		if b.whitelist[domain] {
			return ""
		}
		if reason == "" {
			reason = b.presets[domain]
			if reason == "" && b.domains[domain] {
				reason = "custom"
			}
		}
		_, parent, ok := strings.Cut(domain, ".")
		if !ok {
			return reason
		}
		domain = parent
	}
}

func (b *Blocker) Run(ctx context.Context) {
	for {
		delay := 24 * time.Hour
		if err := b.Reload(); err != nil {
			log.Print("[DNS] list update failed, keeping previous snapshot")
			delay = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
func (b *Blocker) Reload() (err error) {
	if !b.reload.TryLock() {
		return errors.New("reload running")
	}
	defer b.reload.Unlock()
	defer func() {
		b.mu.Lock()
		b.failed = err != nil
		cached := len(b.domains) > 0
		last := b.lastSuccess
		b.mu.Unlock()
		if b.OnReload != nil && len(b.sources) > 0 {
			b.OnReload(err == nil, cached, last)
		}
	}()
	domains := map[string]bool{}
	for _, source := range b.sources {
		var reader io.ReadCloser
		if strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://") {
			reader, err = fetchURL(source)
		} else {
			reader, err = os.Open(source)
		}
		if err != nil {
			return errors.New("source unavailable")
		}
		limit := &io.LimitedReader{R: reader, N: 32 << 20}
		count := parseBlocklist(limit, domains)
		reader.Close()
		if count < 1 || limit.N == 0 {
			return errors.New("invalid or oversized blocklist")
		}
	}
	if b.cachePath != "" && len(domains) > 0 {
		if err = os.MkdirAll(filepath.Dir(b.cachePath), 0700); err != nil {
			return err
		}
		f, e := os.CreateTemp(filepath.Dir(b.cachePath), "blocklist-*")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(domains)
		if e = f.Close(); err != nil {
			return err
		}
		if e != nil {
			return e
		}
		if err = os.Rename(f.Name(), b.cachePath); err != nil {
			return err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.domains = domains

	b.lastSuccess = time.Now()
	return nil
}

func (b *Blocker) Stats() BlockerStats {
	b.mu.RLock()
	defer b.mu.RUnlock()

	total := len(b.domains)
	for d := range b.presets {
		if !b.domains[d] {
			total++
		}
	}
	groups := make([]FilterStatus, 0, len(adfilter.Groups))
	for _, g := range adfilter.Groups {
		groups = append(groups, FilterStatus{Group: g, Enabled: slices.Contains(b.enabled, g.ID)})
	}
	return BlockerStats{Filters: groups, Failed: b.failed, LastSuccess: b.lastSuccess,
		TotalDomains: total,
		Sources:      len(b.sources),
		Whitelist:    len(b.whitelist),
	}
}

type FilterStatus struct {
	adfilter.Group
	Enabled bool `json:"enabled"`
}
type BlockerStats struct {
	Filters      []FilterStatus `json:"filters"`
	Failed       bool           `json:"failed"`
	LastSuccess  time.Time      `json:"lastSuccess"`
	TotalDomains int            `json:"totalDomains"`
	Sources      int            `json:"sources"`
	Whitelist    int            `json:"whitelist"`
}

// AddWhitelist 는 화이트리스트에 도메인을 추가합니다.
func (b *Blocker) AddWhitelist(domain string) {
	domain = normalizeDomain(domain)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.whitelist[domain] = true
}

// RemoveWhitelist 는 화이트리스트에서 도메인을 삭제합니다.
func (b *Blocker) RemoveWhitelist(domain string) {
	domain = normalizeDomain(domain)
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.whitelist, domain)
}

// WhitelistEntries 는 화이트리스트 도메인 목록을 반환합니다.
func (b *Blocker) WhitelistEntries() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()

	result := make([]string, 0, len(b.whitelist))
	for domain := range b.whitelist {
		result = append(result, domain)
	}
	return result
}

// BlocklistSources omits credentials, paths and query parameters.
func (b *Blocker) BlocklistSources() []string {
	result := make([]string, len(b.sources))
	for i, s := range b.sources {
		result[i] = "local file"
		if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			result[i] = u.Scheme + "://" + u.Host
		}
	}
	return result
}

func fetchURL(url string) (io.ReadCloser, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func parseBlocklist(r io.Reader, domains map[string]bool) int {
	count := 0
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// 빈 줄, 주석 건너뛰기
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}

		var domain string

		// hosts 파일 형식: "0.0.0.0 ads.example.com" 또는 "127.0.0.1 ads.example.com"
		if strings.HasPrefix(line, "0.0.0.0") || strings.HasPrefix(line, "127.0.0.1") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				domain = fields[1]
			}
		} else if !strings.Contains(line, " ") && strings.Contains(line, ".") {
			// 도메인 리스트 형식: "ads.example.com"
			domain = line
		}

		if domain == "" {
			continue
		}

		domain = config.Domain(domain)
		if domain == "" || domain == "localhost" {
			continue
		}

		domains[domain] = true
		count++
	}

	if scanner.Err() != nil {
		return -1
	}
	return count
}

func normalizeDomain(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	domain = strings.TrimSuffix(domain, ".")
	return domain
}

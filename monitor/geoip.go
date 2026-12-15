package monitor

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"github.com/oschwald/maxminddb-golang"
	"io"
	"log"
	"net"
	"net/netip"
	"sync"
	"time"
)

// DB-IP Country Lite, December 2026, CC BY 4.0. See DATA.md.
//
//go:embed dbip-country-lite.mmdb.gz
var countries []byte

func bundledDB() (*maxminddb.Reader, error) {
	r, err := gzip.NewReader(bytes.NewReader(countries))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, 32<<20))
	if err != nil {
		return nil, err
	}
	return maxminddb.FromBytes(data)
}

type GeoInfo struct{ Country, CountryCode, Org string }
type GeoIPCache struct {
	mu      sync.RWMutex
	db      *maxminddb.Reader
	trusted []netip.Prefix
}

func NewGeoIPCache(path string, proxies []string) *GeoIPCache {
	g := &GeoIPCache{}
	for _, v := range proxies {
		if p, e := netip.ParsePrefix(v); e == nil {
			g.trusted = append(g.trusted, p)
		}
	}
	var e error
	if path == "" {
		g.db, e = bundledDB()
	} else {
		g.db, e = maxminddb.Open(path)
	}
	if e != nil {
		g.db = nil
		log.Print("[GeoIP] database unavailable")
	}
	return g
}
func (g *GeoIPCache) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.db != nil {
		g.db.Close()
		g.db = nil
	}
}
func (g *GeoIPCache) Version() int64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.db == nil {
		return 0
	}
	return time.Unix(int64(g.db.Metadata.BuildEpoch), 0).UnixMilli()
}
func (g *GeoIPCache) Trusted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, p := range g.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
func (g *GeoIPCache) Lookup(ip string) GeoInfo {
	a := net.ParseIP(ip)
	unknown := GeoInfo{Country: "Unknown", CountryCode: "??"}
	if a == nil {
		return unknown
	}
	if a.IsPrivate() || !a.IsGlobalUnicast() {
		return GeoInfo{Country: "Private", CountryCode: "XX"}
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.db == nil {
		return unknown
	}
	var rec struct {
		Country struct {
			ISO   string            `maxminddb:"iso_code"`
			Names map[string]string `maxminddb:"names"`
		} `maxminddb:"country"`
		Org string `maxminddb:"autonomous_system_organization"`
	}
	if err := g.db.Lookup(a, &rec); err != nil || len(rec.Country.ISO) != 2 {
		return unknown
	}
	return GeoInfo{Country: rec.Country.Names["en"], CountryCode: rec.Country.ISO, Org: rec.Org}
}

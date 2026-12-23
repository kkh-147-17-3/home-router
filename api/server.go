package api

import (
	"context"
	"crypto/tls"
	"home-router/ddns"
	"home-router/dhcp"
	hdns "home-router/dns"
	"home-router/internal/config"
	"home-router/internal/health"
	"home-router/internal/history"
	"home-router/internal/security"
	"home-router/monitor"
	"io/fs"
	"log"
	"net/http"
	"sync"
	"time"
)

type Server struct {
	health          *health.Tracker
	pool            *dhcp.Pool
	cache           *hdns.Cache
	queryLog        *hdns.QueryLog
	blocker         *hdns.Blocker
	dnsServer       *hdns.Server
	cfg             *config.Config
	startTime       time.Time
	wanIP           string
	wanIface        string
	lanIface        string
	mu              sync.RWMutex // wanIP 보호
	sessions        map[string]session
	attempts        map[string]attempt
	cfgMu           sync.RWMutex
	applyNAT        func(*config.Config, string) error
	updateCapture   func([]config.PortForwardEntry)
	history         *history.Store
	outbound        *monitor.Outbound
	journal         *security.Store
	securityEnabled bool
	sessMu          sync.RWMutex
	staticFS        fs.FS
	ddns            *ddns.Manager
	accessLog       *monitor.AccessLog
	geoCache        *monitor.GeoIPCache
}

func NewServer(cfg *config.Config, pool *dhcp.Pool, cache *hdns.Cache,
	queryLog *hdns.QueryLog, blocker *hdns.Blocker, dnsServer *hdns.Server,
	wanIface, lanIface string, staticFS fs.FS,
	ddnsMgr *ddns.Manager, accessLog *monitor.AccessLog, geoCache *monitor.GeoIPCache) *Server {
	if accessLog == nil {
		accessLog = monitor.NewAccessLog(10000)
	}
	if geoCache == nil {
		geoCache = &monitor.GeoIPCache{}
	}
	return &Server{
		outbound: &monitor.Outbound{}, securityEnabled: cfg.Security.Enabled,
		pool:      pool,
		cache:     cache,
		queryLog:  queryLog,
		blocker:   blocker,
		dnsServer: dnsServer,
		cfg:       cfg.Clone(),
		startTime: time.Now(),
		wanIface:  wanIface,
		lanIface:  lanIface,
		sessions:  make(map[string]session), attempts: make(map[string]attempt),
		staticFS: staticFS,
		ddns:     ddnsMgr,
		history:  accessLog.Store, accessLog: accessLog,
		geoCache: geoCache,
	}
}

func (s *Server) SetJournal(j *security.Store, o *monitor.Outbound) { s.journal = j; s.outbound = o }

func (s *Server) SetWANIP(ip string) {
	s.mu.Lock()
	s.wanIP = ip
	s.mu.Unlock()
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	s.securityRoutes(mux)

	mux.HandleFunc("POST /api/auth/logout", s.auth(s.handleLogout))
	mux.HandleFunc("GET /api/monitor/outbound", s.auth(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.outbound.Snapshot()) }))
	mux.HandleFunc("GET /api/monitor/geo", s.auth(s.handleGeo))
	mux.HandleFunc("GET /api/monitor/health", s.auth(s.handleHealth))
	// API routes
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("GET /api/auth/check", s.handleAuthCheck)

	mux.HandleFunc("GET /api/dashboard", s.auth(s.handleDashboard))

	mux.HandleFunc("GET /api/dhcp/leases", s.auth(s.handleDHCPLeases))
	mux.HandleFunc("GET /api/dhcp/pool", s.auth(s.handleDHCPPool))
	mux.HandleFunc("GET /api/dhcp/static-leases", s.auth(s.handleDHCPStaticLeases))
	mux.HandleFunc("POST /api/dhcp/static-leases", s.auth(s.handleDHCPAddStaticLease))
	mux.HandleFunc("DELETE /api/dhcp/static-leases/{mac}", s.auth(s.handleDHCPRemoveStaticLease))

	mux.HandleFunc("GET /api/dns/stats", s.auth(s.handleDNSStats))
	mux.HandleFunc("GET /api/dns/querylog", s.auth(s.handleDNSQueryLog))
	mux.HandleFunc("GET /api/dns/cache/stats", s.auth(s.handleDNSCacheStats))
	mux.HandleFunc("GET /api/dns/blocker/stats", s.auth(s.handleDNSBlockerStats))
	mux.HandleFunc("POST /api/dns/blocker/filters", s.auth(s.handleDNSFilter))
	mux.HandleFunc("POST /api/dns/blocker/reload", s.auth(s.handleDNSBlockerReload))
	mux.HandleFunc("GET /api/dns/blocker/whitelist", s.auth(s.handleDNSWhitelist))
	mux.HandleFunc("POST /api/dns/blocker/whitelist", s.auth(s.handleDNSAddWhitelist))
	mux.HandleFunc("DELETE /api/dns/blocker/whitelist/{domain}", s.auth(s.handleDNSRemoveWhitelist))

	mux.HandleFunc("GET /api/nat/port-forwards", s.auth(s.handleNATPortForwards))
	mux.HandleFunc("POST /api/nat/port-forwards", s.auth(s.handleNATAddPortForward))
	mux.HandleFunc("DELETE /api/nat/port-forwards/{name}", s.auth(s.handleNATRemovePortForward))

	mux.HandleFunc("GET /api/network/wan", s.auth(s.handleNetworkWAN))
	mux.HandleFunc("GET /api/network/lan", s.auth(s.handleNetworkLAN))
	mux.HandleFunc("GET /api/health/summary", s.auth(s.handleHealthSummary))
	mux.HandleFunc("GET /api/health/history", s.auth(s.handleHealthHistory))
	mux.HandleFunc("GET /api/health/incidents", s.auth(s.handleIncidents))
	mux.HandleFunc("GET /api/health/incidents/{id}/context", s.auth(s.handleIncidentContext))

	mux.HandleFunc("GET /api/system/config", s.auth(s.handleSystemConfig))
	mux.HandleFunc("GET /api/system/uptime", s.auth(s.handleSystemUptime))
	mux.HandleFunc("GET /api/system/logs", s.auth(s.handleSystemLogs))

	mux.HandleFunc("GET /api/sse/dns-querylog", s.auth(s.handleSSEDNSQueryLog))
	mux.HandleFunc("GET /api/sse/system-logs", s.auth(s.handleSSESystemLogs))

	// DDNS routes
	mux.HandleFunc("GET /api/ddns/status", s.auth(s.handleDDNSStatus))
	mux.HandleFunc("POST /api/ddns/update", s.auth(s.handleDDNSUpdate))
	mux.HandleFunc("POST /api/ddns/config", s.auth(s.handleDDNSConfig))

	// Monitor routes
	mux.HandleFunc("GET /api/monitor/access-log", s.auth(s.handleMonitorAccessLog))
	mux.HandleFunc("GET /api/monitor/stats", s.auth(s.handleMonitorStats))
	mux.HandleFunc("GET /api/monitor/traffic", s.auth(s.handleMonitorTraffic))
	mux.HandleFunc("GET /api/monitor/connections", s.auth(s.handleMonitorConnections))
	mux.HandleFunc("GET /api/sse/access-log", s.auth(s.handleSSEAccessLog))

	// SPA — embedded frontend
	if s.staticFS != nil {
		mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
		mux.Handle("/", spaHandler{fs: http.FileServerFS(s.staticFS), staticFS: s.staticFS})
	}

	return http.NewCrossOriginProtection().Handler(s.protect(mux))
}

func (s *Server) Start(ctx context.Context, addr string) {

	cert, key := s.cfg.Web.CertFile, s.cfg.Web.KeyFile
	server := &http.Server{
		ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		Addr:      addr,
		Handler:   s.handler(),
	}

	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				s.sessMu.Lock()
				s.prune(now)
				s.sessMu.Unlock()
			}
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(shutCtx)
	}()

	log.Printf("[Web UI] Starting HTTPS server on %s", addr)
	ln, err := listenAdmin(ctx, s.lanIface, addr)
	if err != nil {
		log.Printf("[Web UI] LAN listen failed: %v", err)
		return
	}
	if err := server.ServeTLS(ln, cert, key); err != nil && err != http.ErrServerClosed {
		log.Printf("[Web UI] HTTPS server error: %v", err)
	}
}

// spaHandler serves static files and falls back to index.html for SPA routing
type spaHandler struct {
	fs       http.Handler
	staticFS fs.FS
}

func (h spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Try to serve the file directly
	path := r.URL.Path
	if path == "/" {
		path = "index.html"
	} else {
		path = path[1:] // remove leading /
	}

	// Check if file exists
	if _, err := fs.Stat(h.staticFS, path); err == nil {
		h.fs.ServeHTTP(w, r)
		return
	}

	// Fall back to index.html for SPA routing
	r.URL.Path = "/"
	h.fs.ServeHTTP(w, r)
}

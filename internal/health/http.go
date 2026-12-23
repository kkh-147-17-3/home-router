package health

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"home-router/internal/config"
)

// Web probes never resolve Host, follow redirects, use proxies, or forward
// credentials. The caller supplies a validated numeric destination.
func request(ctx context.Context, method, url, address string) (*http.Response, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	transport := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32768,
		DialContext: func(c context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(c, "tcp4", address)
		},
	}
	client := http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func webProbe(ctx context.Context, check config.HTTPCheck, f config.PortForwardEntry) (string, string) {
	scheme, host := "http", check.Host
	if check.HTTPS {
		scheme = "https"
	}
	if host == "" {
		host = f.InternalIP
	}
	addr := net.JoinHostPort(f.InternalIP, strconv.Itoa(f.InternalPort))
	r, err := request(ctx, http.MethodHead, scheme+"://"+host+"/", addr)
	if err != nil {
		return Failed, "No valid response from LAN target. Check connectivity and TLS settings."
	}
	defer r.Body.Close()
	detail := fmt.Sprintf("HEAD / · HTTP %d from LAN target", r.StatusCode)
	if r.StatusCode >= 500 {
		return Failed, detail
	}
	if r.StatusCode >= 400 {
		return Unknown, detail + " · request not accepted"
	}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		expires := time.Until(r.TLS.PeerCertificates[0].NotAfter)
		detail += fmt.Sprintf(" · certificate expires in %d days", int(expires.Hours()/24))
		if expires < 14*24*time.Hour {
			return Failed, detail
		}
	}
	return OK, detail
}

func tunnelProbe(ctx context.Context, port int) (string, string) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	r, err := request(ctx, http.MethodGet, "http://"+address+"/ready", address)
	if err != nil {
		return Unknown, "Local readiness endpoint unavailable"
	}
	defer r.Body.Close()
	var body struct {
		Count *int `json:"readyConnections"`
	}
	if err = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.Count == nil || *body.Count < 0 {
		return Unknown, "Unexpected readiness response"
	}
	if r.StatusCode == http.StatusServiceUnavailable && *body.Count == 0 {
		return Failed, "No ready tunnel connections"
	}
	if r.StatusCode != http.StatusOK || *body.Count == 0 {
		return Unknown, "Inconsistent readiness response"
	}
	return OK, fmt.Sprintf("%d ready tunnel connections", *body.Count)
}

func (t *Tracker) webChecks(ctx context.Context, forwards []config.PortForwardEntry) {
	if p := t.cfg.CloudflaredReadyPort; p > 0 {
		state, detail := tunnelProbe(ctx, p)
		if ctx.Err() == nil {
			t.observe("service.tunnel", "Cloudflare Tunnel readiness", Warning, state, detail, 2)
		}
	}
	for _, check := range t.cfg.HTTPChecks {
		if ctx.Err() != nil {
			return
		}
		key := "service.http." + strconv.Itoa(check.ExternalPort)
		state, detail := Unknown, "No matching TCP forward configured"
		for _, f := range forwards {
			if f.Protocol == "tcp" && f.ExternalPort == check.ExternalPort {
				state, detail = webProbe(ctx, check, f)
				break
			}
		}
		if ctx.Err() == nil {
			t.observe(key, fmt.Sprintf("Web service on TCP %d", check.ExternalPort), Warning, state, detail, 2)
		}
	}
}

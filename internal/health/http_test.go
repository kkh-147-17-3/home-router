package health

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"home-router/internal/config"
)

func TestForwardHTTPBoundToConfiguredTarget(t *testing.T) {
	code := http.StatusFound
	for _, statusCode := range []int{code, http.StatusBadGateway, http.StatusMethodNotAllowed} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "HEAD" || r.URL.Path != "/" || r.Host != "service.example.test" || r.Header.Get("Authorization") != "" {
				t.Errorf("unexpected probe %s %s %s", r.Method, r.URL.Path, r.Host)
			}
			w.Header().Set("Location", "/unrequested")
			w.WriteHeader(statusCode)
		}))
		f := config.PortForwardEntry{ExternalPort: 8080, Protocol: "tcp", InternalIP: "127.0.0.1", InternalPort: srv.Listener.Addr().(*net.TCPAddr).Port}
		check := config.HTTPCheck{ExternalPort: 8080, Host: "service.example.test"}
		h := tracker(t)
		h.cfg.HTTPChecks = []config.HTTPCheck{check}
		h.webChecks(t.Context(), nil)
		if h.Snapshot().Checks["service.http.8080"].Status != Unknown {
			t.Fatal("probe without a forward")
		}
		for range 2 {
			h.webChecks(t.Context(), []config.PortForwardEntry{f})
		}
		srv.Close()
		expected := map[int]string{302: OK, 502: Failed, 405: Unknown}
		got := h.Snapshot().Checks["service.http.8080"]
		if got.Status != expected[statusCode] {
			t.Fatal(got)
		}
	}
}

func TestTunnelReadiness(t *testing.T) {
	for _, tt := range []struct {
		code, count int
		want        string
	}{{200, 2, OK}, {503, 0, Failed}, {200, 0, Unknown}, {404, 0, Unknown}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/ready" {
				t.Error(r.URL.Path)
			}
			w.WriteHeader(tt.code)
			fmt.Fprintf(w, `{"readyConnections":%d}`, tt.count)
		}))
		state, detail := tunnelProbe(context.Background(), srv.Listener.Addr().(*net.TCPAddr).Port)
		srv.Close()
		if state != tt.want {
			t.Fatal(detail)
		}
	}
}

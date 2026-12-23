package health

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"home-router/internal/config"
)

func certificate(path string, now time.Time) (string, string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Unknown, "Certificate file unavailable"
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return Unknown, "Certificate could not be read"
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return Unknown, "Invalid certificate"
	}
	days := int(math.Floor(cert.NotAfter.Sub(now).Hours() / 24))
	return status(days >= 14 && !now.Before(cert.NotBefore)), fmt.Sprintf("Configured certificate · %d days to expiry", days)
}

func (t *Tracker) slowChecks(ctx context.Context, src Sources) {
	every(ctx, time.Minute, func() {
		if src.CertFile != "" {
			state, detail := certificate(src.CertFile, time.Now())
			t.observe("service.tls", "Admin TLS certificate", Warning, state, detail, 1)
		}
		forwards := src.Forwards()
		t.nat(ctx, src, forwards)
		t.unit(ctx)
		if t.cfg.ActiveProbes {
			t.ddns(ctx, src)
			t.webChecks(ctx, forwards)
			if t.cfg.CheckForwards {
				t.forwardChecks(ctx, forwards)
			}
		}
	})
}

func (t *Tracker) unit(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(c, "systemctl", "show", "cloudflared.service", "-p", "LoadState,ActiveState,UnitFileState").Output()
	if err != nil || !strings.Contains(string(output), "LoadState=loaded") {
		if _, exists := t.Snapshot().Checks["service.cloudflared"]; exists && ctx.Err() == nil {
			t.observe("service.cloudflared", "Cloudflared service", Warning, Unknown, "Service state unavailable", 1)
		}
		return
	}
	active := strings.Contains(string(output), "ActiveState=active")
	if !active && !strings.Contains(string(output), "UnitFileState=enabled") {
		t.forget("service.cloudflared")
		return
	}
	detail := "Service inactive"
	if active {
		detail = "Process active · remote tunnel not verified"
	}
	t.observe("service.cloudflared", "Cloudflared service", Warning, status(active), detail, 2)
}

func (t *Tracker) ddns(ctx context.Context, src Sources) {
	app := src.App()
	if !app.DDNS || app.DDNSProxied || app.DDNSIP == "" || len(src.Upstreams) == 0 {
		t.forget("service.ddns.lookup")
		return
	}
	server := src.Upstreams[0]
	if net.ParseIP(server) != nil {
		server = net.JoinHostPort(server, "53")
	}
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(app.DDNSName), dns.TypeA)
	client := dns.Client{Timeout: 2 * time.Second}
	reply, _, err := client.ExchangeContext(ctx, q, server)
	state, detail := Unknown, "Resolver unavailable"
	if err == nil && reply != nil && !reply.Truncated {
		state = Failed
		detail = "No matching IPv4 record at the first configured resolver"
		for _, rr := range reply.Answer {
			if a, ok := rr.(*dns.A); ok && a.A.String() == app.DDNSIP {
				state = OK
				detail = "IPv4 record matches the WAN address"
				break
			}
		}
	}
	t.observe("service.ddns.lookup", "DDNS resolution", Warning, state, detail, 3)
}

// Drop retired checks without suggesting a successful test.
func (t *Tracker) forget(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.forgetLocked(key)
}

func (t *Tracker) forgetLocked(key string) {
	if v := t.latest[key]; v != nil && v.Status == "open" {
		t.transition(v, time.Now().UnixMilli(), "interrupted", "Check removed")
	}
	delete(t.current.Checks, key)
	delete(t.pending, key)
}

func (t *Tracker) forwardChecks(ctx context.Context, forwards []config.PortForwardEntry) {
	keys := map[string]bool{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, v := range forwards {
		if v.Protocol != "tcp" {
			continue
		}
		if len(keys) >= 32 {
			break
		}
		key := "service.tcp." + strconv.Itoa(v.ExternalPort)
		keys[key] = true
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Go(func() {
			defer func() { <-sem }()
			d := net.Dialer{Timeout: 2 * time.Second}
			conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(v.InternalIP, strconv.Itoa(v.InternalPort)))
			detail := "LAN destination did not accept TCP"
			if err == nil {
				conn.Close()
				detail = "LAN destination accepted TCP · public path not tested"
			}
			if ctx.Err() == nil {
				t.observe(key, fmt.Sprintf("Forward TCP %d", v.ExternalPort), Warning, status(err == nil), detail, 2)
			}
		})
	}
	wg.Wait()
	for k := range t.Snapshot().Checks {
		if strings.HasPrefix(k, "service.tcp.") && !keys[k] {
			t.forget(k)
		}
	}
}

// Inspect only the router-owned rules. No shell, writes or firewall changes.
func (t *Tracker) nat(ctx context.Context, src Sources, forwards []config.PortForwardEntry) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	nat, e1 := exec.CommandContext(c, "iptables-save", "-t", "nat").Output()
	filter, e2 := exec.CommandContext(c, "iptables-save", "-t", "filter").Output()
	state, detail := Unknown, "Could not read iptables"
	if e1 == nil && e2 == nil {
		state, detail = rules(string(nat), string(filter), src, forwards)
	}
	t.observe("nat.rules", "NAT and forwarding rules", Critical, state, detail, 2)
}

// iptables-save canonicalizes host masks and reorders matches. Compare
// argument/value pairs so a similarly named interface or port cannot match.
func hasRule(lines []string, chain string, want ...string) bool {
	for _, line := range lines {
		if !strings.HasPrefix(line, "-A "+chain+" ") {
			continue
		}
		fields := strings.Fields(line)
		found := true
		for i := 0; i < len(want); i += 2 {
			j := slices.Index(fields, want[i])
			if j < 0 || j+1 >= len(fields) || fields[j-1] == "!" {
				found = false
				break
			}
			value := fields[j+1]
			if want[i] == "-d" {
				value = strings.TrimSuffix(value, "/32")
			}
			if value == "ESTABLISHED,RELATED" {
				value = "RELATED,ESTABLISHED"
			}
			if value != want[i+1] {
				found = false
				break
			}
		}
		if found {
			return true
		}
	}
	return false
}

func rules(nat, filter string, src Sources, forwards []config.PortForwardEntry) (string, string) {
	n := strings.Split(nat, "\n")
	f := strings.Split(filter, "\n")
	for _, line := range []string{"-A POSTROUTING -o " + src.WAN + " -j MASQUERADE", "-A PREROUTING -j HR-DNAT", "-A POSTROUTING -j HR-SNAT"} {
		if !slices.Contains(n, line) {
			return Failed, "Missing: " + line
		}
	}
	for _, line := range []string{"-A FORWARD -j HOME-ROUTER", "-A HOME-ROUTER -j HR-SERVICES", "-A HOME-ROUTER -i " + src.LAN + " -o " + src.WAN + " -j ACCEPT", "-A HOME-ROUTER -i " + src.LAN + " -o " + src.LAN + " -j ACCEPT"} {
		if !slices.Contains(f, line) {
			return Failed, "Missing: " + line
		}
	}
	if !hasRule(f, "HOME-ROUTER", "-i", src.WAN, "-o", src.LAN, "--state", "RELATED,ESTABLISHED", "-j", "ACCEPT") &&
		!hasRule(f, "HOME-ROUTER", "-i", src.WAN, "-o", src.LAN, "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT") {
		return Failed, "Missing WAN return-traffic rule"
	}
	for _, p := range forwards {
		dest := net.JoinHostPort(p.InternalIP, strconv.Itoa(p.InternalPort))
		if !hasRule(n, "HR-DNAT", "-i", src.WAN, "-p", p.Protocol, "--dport", strconv.Itoa(p.ExternalPort), "-j", "DNAT", "--to-destination", dest) {
			return Failed, fmt.Sprintf("Missing DNAT mapping for %s %d", p.Protocol, p.ExternalPort)
		}
		if !hasRule(f, "HR-SERVICES", "-i", src.WAN, "-p", p.Protocol, "-d", p.InternalIP, "--dport", strconv.Itoa(p.InternalPort), "--ctstate", "DNAT", "-j", "ACCEPT") {
			return Failed, fmt.Sprintf("Missing forwarding permission for %s %d", p.Protocol, p.ExternalPort)
		}
	}
	return OK, fmt.Sprintf("Router chains, masquerade and %d DNAT mappings present", len(forwards))
}

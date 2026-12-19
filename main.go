package main

import (
	"flag"
	"fmt"
	"home-router/api"
	"home-router/ddns"
	"home-router/dhcp"
	hdns "home-router/dns"
	"home-router/internal/config"
	"home-router/internal/history"
	"home-router/internal/iface"
	"home-router/internal/security"
	"home-router/monitor"
	"home-router/nat"
	"home-router/network"
	"home-router/web"
	"io/fs"
	"log"
	"net"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"golang.org/x/net/context"
)

func main() {
	// 1. config 읽기
	log.Println("[1/7] 설정 파일 읽는 중...")
	path := flag.String("config", "config.yml", "YAML settings file")
	check := flag.Bool("check", false, "validate settings and exit without changing networking")
	flag.Parse()
	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	if *check {
		log.Println("config OK")
		return
	}
	store, err := history.Open(cfg.Monitor.Database, cfg.Monitor.RetentionDays, cfg.Monitor.MaxMB)
	if err != nil {
		log.Printf("[history] unavailable: %v", err)
	} else {
		defer store.Close()
	}
	journal, err := security.Open(cfg.Security, store)
	if err != nil {
		log.Printf("[security] journal unavailable: %v", err)
	}
	if journal != nil {
		defer journal.Close()
		journal.TryRecord(security.Event{Kind: "config.snapshot", Fingerprint: security.ForwardDigest(cfg.PortForwarding)})
	}
	log.Println("[1/7] 설정 파일 로드 완료")

	// 2. LAN IP 설정
	log.Println("[2/7] LAN 인터페이스 설정 중...")
	lanIface, err := iface.FindInterfaceByMac(cfg.Network.Lan.MacAddress)
	if err != nil {
		log.Fatalf("LAN 인터페이스를 찾을 수 없습니다: %v", err)
	}

	log.Println("[3/7] WAN 인터페이스 찾는 중...")
	wanIface, err := iface.FindInterfaceByMac(cfg.Network.Wan.MacAddress)
	if err != nil {
		log.Fatalf("WAN 인터페이스를 찾을 수 없습니다: %v", err)
	}

	err = network.SetIP(cfg.Network.Lan.MacAddress, cfg.Network.Lan.Subnet)
	if err != nil {
		log.Fatalf("LAN IP 설정에 실패했습니다: %v", err)
	}
	log.Printf("[2/7] LAN 설정 완료 (인터페이스: %s, 서브넷: %s)", lanIface.Attrs().Name, cfg.Network.Lan.Subnet)

	leaseFile := cfg.Dhcp.LeaseFile
	if leaseFile == "" {
		leaseFile = "/var/lib/home-router/leases.json"
	}
	pool := dhcp.NewPool(
		net.ParseIP(cfg.Dhcp.Server.RangeStart),
		net.ParseIP(cfg.Dhcp.Server.RangeEnd),
		leaseFile,
		cfg.Dhcp.StaticLeases,
		lanIface.Attrs().Name,
	)

	if journal != nil {
		for _, l := range append(pool.ActiveLeases(), pool.StaticLeaseList()...) {
			journal.TryRecord(security.Event{Kind: "lease.initial", Device: journal.Device(l.MAC), Target: l.IP})
		}
		pool.OnLease = func(kind, mac, ip string) {
			journal.TryRecord(security.Event{Kind: "lease." + kind, Device: journal.Device(mac), Target: ip})
		}
	}
	// WAN 링크 활성화 (DHCP 클라이언트가 DISCOVER 송신하려면 link UP 필요)
	if err := network.LinkUp(wanIface); err != nil {
		log.Fatalf("WAN 인터페이스 활성화에 실패했습니다: %v", err)
	}

	// 3. NAT 활성화
	log.Printf("[3/7] NAT 활성화 중 (인터페이스: %s)...", wanIface.Attrs().Name)
	err = nat.Enable(wanIface.Attrs().Name, lanIface.Attrs().Name)
	if err != nil {
		log.Fatalf("NAT 활성화에 실패했습니다: %v", err)
	}
	log.Println("[3/7] NAT 활성화 완료")

	apply := func(c *config.Config, ip string) error { return nat.Apply(c, wanIface.Attrs().Name, ip) }
	if err := apply(cfg, ""); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// 4. DNS 서버 시작
	var dnsBlocker *hdns.Blocker
	var dnsCache *hdns.Cache
	var dnsQueryLog *hdns.QueryLog
	var dnsServer *hdns.Server
	if cfg.Dns.Enabled {
		log.Println("[4/7] DNS 서버 시작 중...")
		dnsBlocker = hdns.NewBlocker(cfg.Dns.Blocklists, cfg.Dns.Whitelist, filepath.Join(filepath.Dir(cfg.Monitor.Database), "blocklist"))
		dnsBlocker.SetAdFilters(cfg.Dns.AdFilters)
		dnsCache = hdns.NewCache(cfg.Dns.CacheSize)
		dnsQueryLog = hdns.NewQueryLog(cfg.Dns.LogSize)
		dnsQueryLog.Store = store
		dnsQueryLog.Label = pool.Label
		if journal != nil {
			dnsQueryLog.Device = func(ip string) string { return journal.Device(pool.DeviceMAC(ip)) }
			dnsBlocker.OnReload = func(ok, cached bool, last time.Time) {
				result := "failure"
				if ok {
					result = "success"
				}
				summary := fmt.Sprintf("snapshot=%t", cached)
				if !last.IsZero() {
					summary += " lastSuccess=" + last.UTC().Format(time.RFC3339)
				}
				journal.TryRecord(security.Event{Kind: "dns.reload", Outcome: result, Target: "blocklist", After: summary})
			}
		}

		listenAddr := cfg.Dns.Listen
		if len(listenAddr) == 0 {
			listenAddr = cfg.Dhcp.Server.Gateway + ":53"
		}

		dnsServer = hdns.NewServer(listenAddr, cfg.Dns.Upstream, dnsBlocker, dnsCache, dnsQueryLog)
		go func() {
			for ctx.Err() == nil {
				if err := dnsServer.Run(ctx); err != nil {
					log.Printf("[DNS] not ready: %v", err)
				}
				select {
				case <-time.After(5 * time.Second):
				case <-ctx.Done():
					return
				}
			}
		}()
		cfg.Dhcp.Server.Dns = cfg.Dhcp.Server.Gateway
	}

	// 5. DHCP 서버 시작 (인터페이스 복구 자동 재시작)
	log.Printf("[5/7] DHCP 서버 시작 중 (인터페이스: %s, 범위: %s ~ %s)...", lanIface.Attrs().Name, cfg.Dhcp.Server.RangeStart, cfg.Dhcp.Server.RangeEnd)
	go func() {
		lanName := lanIface.Attrs().Name
		for {
			if dnsServer != nil && !dnsServer.Ready() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
					continue
				}
			}
			err := dhcp.RunServer(ctx, lanName, pool, cfg, func() bool { return dnsServer == nil || dnsServer.Ready() })
			if ctx.Err() != nil {
				return
			}
			log.Printf("[DHCP Server] 종료: %v, 인터페이스 복구 대기 중...", err)

			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			newLan, waitErr := iface.WaitForInterface(cfg.Network.Lan.MacAddress, ctx)
			if waitErr != nil {
				return
			}
			if lanName != newLan.Attrs().Name {
				log.Print("LAN interface renamed, restart required")
				cancel()
				return
			}

			if setErr := network.SetIP(cfg.Network.Lan.MacAddress, cfg.Network.Lan.Subnet); setErr != nil {
				log.Printf("[LAN] IP 재설정 실패: %v", setErr)
			}
			log.Printf("[DHCP Server] 인터페이스 복구됨 (%s), 재시작", lanName)
		}
	}()
	log.Println("[5/7] DHCP 서버 기동 요청")

	// DDNS Manager
	ddnsMgr := ddns.NewManager(
		cfg.Ddns.Enabled, cfg.Ddns.Provider, cfg.Ddns.Domain,
		cfg.Ddns.Token, cfg.Ddns.ZoneID, cfg.Ddns.RecordID,
		cfg.Ddns.Proxied, cfg.Ddns.UpdateURL,
	)

	// conntrack 바이트 카운터 활성화
	if journal != nil {
		ddnsMgr.OnUpdate = func(provider, ip string, ok bool) {
			result := "failure"
			if ok {
				result = "success"
			}
			journal.TryRecord(security.Event{Kind: "ddns.update", Outcome: result, Target: ip, Service: provider})
		}
	}
	go ddnsMgr.Run(ctx)
	monitor.EnableConntrackAcct()

	// Monitor (Access Log는 항상 생성, Watcher는 enabled일 때만)
	monitorLogSize := cfg.Monitor.LogSize
	if monitorLogSize <= 0 {
		monitorLogSize = 10000
	}
	accessLog := monitor.NewAccessLog(monitorLogSize)
	accessLog.Store = store
	geoCache := monitor.NewGeoIPCache(cfg.Monitor.GeoIP, cfg.Monitor.TrustedProxies)
	defer geoCache.Close()

	if cfg.Monitor.Enabled {
		watcher := monitor.NewWatcher(ctx, wanIface.Attrs().Name, accessLog, geoCache)
		defer watcher.Stop()
		log.Println("[Monitor] WAN 접근 모니터링 시작")
	}

	// 포워딩된 서비스로 들어오는 인바운드 요청의 애플리케이션 계층(SNI/HTTP Host·method) 캡처
	var capture *monitor.Capture
	var stopCapture context.CancelFunc
	resetCapture := func(rules []config.PortForwardEntry) {
		if capture != nil {
			stopCapture()
			capture.Wait()
		}
		var targets []monitor.CaptureTarget
		for _, pf := range rules {
			targets = append(targets, monitor.CaptureTarget{Name: pf.Name, InternalIP: pf.InternalIP, InternalPort: pf.InternalPort, Protocol: pf.Protocol})
		}
		accessLog.Targets(targets)
		if !cfg.Monitor.DeepInspect {
			return
		}
		var sub context.Context
		sub, stopCapture = context.WithCancel(ctx)
		capture = monitor.NewCapture(sub, wanIface.Attrs().Name, targets, accessLog, geoCache)
	}
	resetCapture(cfg.PortForwarding)
	outbound := &monitor.Outbound{}
	if journal != nil {
		outbound.OnSample = func(bytes map[string]int64) {
			if !journal.Sampling() {
				return
			}
			for ip, n := range bytes {
				if dev := journal.Device(pool.DeviceMAC(ip)); dev != "" {
					journal.TryRecord(security.Event{Kind: "sample.outbound", Device: dev, Count: n})
				}
			}
		}
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			start := time.Now()
			var lastCheck time.Time
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				stDDNS := ddnsMgr.Status()
				if stDDNS.Enabled && stDDNS.LastIP != "" && stDDNS.LastIP != stDDNS.LastSuccessIP && !stDDNS.ChangedAt.IsZero() && time.Since(stDDNS.ChangedAt) >= time.Minute && time.Since(lastCheck) >= time.Minute {
					lastCheck = time.Now()
					journal.TryRecord(security.Event{Kind: "ddns.mismatch", Service: stDDNS.Provider, Target: stDDNS.LastIP, Count: time.Since(stDDNS.ChangedAt).Milliseconds()})
				}
				var drops uint64
				if dnsQueryLog != nil {
					drops = dnsQueryLog.Dropped.Load()
				}
				journal.Check("SSE", true, true, accessLog.Dropped.Load()+drops)
				journal.Check("audit", true, true, journal.Dropped())
				st := store.Status()
				lost, _ := st["dropped"].(uint64)
				journal.Check("events.db", true, st["available"] == true, lost)
				journal.Check("GeoIP", cfg.Monitor.Enabled, geoCache.Version() != 0, 0)
				if time.Since(start) >= time.Minute {
					journal.Check("WAN", cfg.Monitor.Enabled, accessLog.Running(), 0)
					journal.Check("DNS", cfg.Dns.Enabled, dnsServer.Ready(), 0)
					journal.Check("inspection", cfg.Monitor.DeepInspect, accessLog.Inspecting() || !accessLog.HasTargets(), 0)
				}
			}
		}()
	}
	if cfg.Monitor.Enabled {
		go outbound.Run(ctx, cfg.Network.Lan.Subnet, geoCache)
	}

	// 6. Web UI 서버 시작
	var apiServer *api.Server
	if cfg.Web.Enabled {
		log.Println("[6/7] Web UI 서버 시작 중...")
		listen := cfg.Web.Listen
		var staticFS fs.FS
		distFS, err := fs.Sub(web.DistFS, "dist")
		if err == nil {
			// dist 디렉토리 존재 여부 확인
			if _, statErr := fs.Stat(distFS, "index.html"); statErr == nil {
				staticFS = distFS
			}
		}

		apiServer = api.NewServer(cfg, pool, dnsCache, dnsQueryLog, dnsBlocker, dnsServer,
			wanIface.Attrs().Name, lanIface.Attrs().Name, staticFS,
			ddnsMgr, accessLog, geoCache)
		apiServer.SetJournal(journal, outbound)
		apiServer.SetNetworkHooks(apply, resetCapture)
		go apiServer.Start(ctx, listen)
		log.Printf("[6/7] Web UI 기동 요청 (%s)", listen)
	}

	// 7. DHCP 클라이언트 시작 (WAN IP 받기)
	log.Printf("[7/7] DHCP 클라이언트 시작 중 (인터페이스: %s)...", wanIface.Attrs().Name)
	client, err := dhcp.RunClient(wanIface.Attrs().Name, ctx)
	if err != nil {
		log.Fatalf("DHCP 클라이언트 시작에 실패했습니다: %v", err)
	}
	log.Println("[7/7] DHCP 클라이언트 시작 완료, WAN IP 대기 중...")

	var current, announced string
	var gateway net.IP
	var lease *nclient4.Lease
	var retry <-chan time.Time
	started := false
	for {
		select {
		case <-ctx.Done():
			return
		case next, ok := <-client:
			if !ok {
				return
			}
			lease = next
		case <-retry:
		}
		retry = nil
		var addr, cidr string
		var gw net.IP
		if lease != nil {
			ack := lease.ACK
			bits, _ := ack.SubnetMask().Size()
			if bits == 0 || len(ack.Router()) == 0 {
				log.Print("[WAN] incomplete lease")
				continue
			}
			addr = ack.YourIPAddr.String()
			cidr = fmt.Sprintf("%s/%d", addr, bits)
			gw = ack.Router()[0]
		}
		reconcile := func() error {
			if current != "" && current != cidr {
				if err := network.ClearWAN(cfg.Network.Wan.MacAddress, current, gateway); err != nil {
					return err
				}
				current = ""
				gateway = nil
			}
			if cidr != "" {
				if err := network.SetIP(cfg.Network.Wan.MacAddress, cidr); err != nil {
					return err
				}
				current = cidr
				if err := network.SetDefaultRoute(cfg.Network.Wan.MacAddress, gw); err != nil {
					return err
				}
				gateway = gw
			}
			if addr != announced {
				var err error
				if apiServer != nil {
					err = apiServer.ChangeWAN(addr)
				} else {
					err = apply(cfg, addr)
				}
				if err != nil {
					return err
				}
				journal.TryRecord(security.Event{Kind: "wan.address", Before: announced, After: addr, Target: addr, Outcome: "success"})
				announced = addr
				ddnsMgr.UpdateIP(addr)
			}
			if !started && dnsBlocker != nil && addr != "" {
				started = true
				go dnsBlocker.Run(ctx)
			}
			return nil
		}
		if err := reconcile(); err != nil {
			log.Printf("[WAN] retry: %v", err)
			retry = time.After(5 * time.Second)
		}
	}
}

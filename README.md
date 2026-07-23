# 🛜 home-router

> **일반 PC를 가정용 공유기로 — Go로 처음부터 구현한 소프트웨어 라우터**

`Go 1.26` · `React 19 + TypeScript` · `Vite` · `Ant Design` · `netlink` · `iptables` · `SSE`

---

## 📌 프로젝트 개요

NIC 2개(WAN/LAN)를 꽂은 평범한 리눅스 PC를 **가정용 공유기로 동작시키는 소프트웨어 라우터**입니다. 상용 공유기의 펌웨어에 의존하는 대신, NAT·DHCP·DNS·DDNS·트래픽 모니터링 같은 라우터의 핵심 기능을 **외부 데몬(dnsmasq 등) 없이 Go로 직접 구현**했습니다. 네트워크 전 계층(L2 ARP ~ L7 DNS)을 직접 제어하면서 동작 원리를 학습하고, 운영 상태를 한눈에 보고 제어할 수 있도록 **React 관리 대시보드**를 함께 만들었습니다.

| 항목 | 내용 |
|------|------|
| 유형 | 리눅스 기반 소프트웨어 라우터 (단일 바이너리) |
| 백엔드 | Go 1.26 |
| 프론트엔드 | React 19 + TypeScript · Vite · Ant Design · Recharts |
| 대상 OS | Linux (netlink / iptables / `/proc` 사용, root 권한 필요) |
| 핵심 의존성 | `insomniacslk/dhcp`, `miekg/dns`, `vishvananda/netlink` |
| 배포 | `go:embed`로 프론트엔드를 바이너리에 내장 → systemd 단일 실행 |

---

## 🏗 시스템 아키텍처

![시스템 아키텍처](docs/system-architecture.drawio.png)

왼쪽 세로축이 실제 패킷 경로입니다 — 인터넷 ↔ **NAT/포트포워딩** ↔ LAN 클라이언트. LAN 클라이언트는 **DHCP 서버**로 IP를, **DNS 서버**로 이름 해석을 받고, 모든 외부 트래픽은 NAT를 거쳐 인터넷으로 나갑니다. **WAN IP가 바뀌면** DHCP 클라이언트가 이를 이벤트로 전파해 DDNS 레코드와 포트포워딩 DNAT 규칙이 자동으로 재계산됩니다. 모든 구성요소는 오른쪽의 **REST API + SSE** 계층으로 노출되어 React 대시보드에서 실시간으로 조회·제어됩니다.

<details>
<summary>패키지 부트스트랩 구조</summary>

`main.go`가 순차적으로 서비스를 기동합니다:
설정 로드(`internal/config`) → LAN 인터페이스 IP 설정(`network`) → NAT 활성화(`nat`) → DNS 서버(`dns`) → DHCP 서버(`dhcp`) → Web/API 서버(`api`) → WAN DHCP 클라이언트(`dhcp`). 모니터링(`monitor`)·DDNS(`ddns`)는 API 서버에 연결되어 동작합니다.
</details>

> 부트스트랩 순서, WAN IP 변경 이벤트 전파, DNS 질의 처리 흐름 등 상세 다이어그램은 [docs/architecture.md](docs/architecture.md)를 참고하세요. 원본 다이어그램: [docs/system-architecture.drawio](docs/system-architecture.drawio)

---

## ⚙️ 주요 기능

| 기능 | 설명 | 핵심 구현 포인트 | 위치 |
|------|------|------------------|------|
| **NAT / 포트포워딩** | LAN→WAN 마스커레이딩 및 외부 포트 → 내부 호스트 DNAT | 전용 `HOME-ROUTER` iptables 체인, TCP MSS 클램핑, **헤어핀 NAT**, 규칙 멱등 처리 | `nat/forward.go` |
| **DHCP 서버** | LAN 클라이언트에 IP 임대 (DISCOVER/REQUEST/RELEASE/DECLINE) | IP 풀 관리, 고정 임대(MAC→IP), **ARP 프로브로 IP 충돌 사전 탐지**, 임대 JSON 영속화 | `dhcp/server.go`, `dhcp/pool.go` |
| **DHCP 클라이언트** | WAN 인터페이스 IP 자동 획득·갱신 | 임대 50% 시점 갱신, 지수 백오프 재시도, **WAN IP 변경 이벤트 전파** | `dhcp/client.go` |
| **DNS 서버** | 업스트림 포워딩 + 로컬 캐시 + 광고 차단 | TTL 기반 캐시(히트율 추적, 업스트림 실패 시 stale 폴백), blocklist(StevenBlack 등) + 화이트리스트, 쿼리 로그, 역방향 DNS | `dns/server.go`, `dns/cache.go`, `dns/blocker.go`, `dns/querylog.go` |
| **DDNS** | WAN IP 변경 시 외부 DNS 레코드 자동 갱신 | Cloudflare / DuckDNS / 커스텀 웹훅 지원, 토큰 마스킹, 수동 강제 갱신 | `ddns/ddns.go` |
| **트래픽 모니터링** | 인바운드 접속·호스트별 트래픽 추적 | iptables LOG 파싱 + `/proc/net/nf_conntrack` 직접 파싱, 호스트·목적지별 집계, **GeoIP(국가/조직) 조회** | `monitor/watcher.go`, `monitor/traffic.go`, `monitor/geoip.go` |
| **인증** | 대시보드 접근 보호 | bcrypt 해시 + 세션 토큰 쿠키(HttpOnly, SameSite=Strict, 24h), 비밀번호 미설정 시 자동 비활성 | `api/middleware.go` |
| **실시간 스트리밍** | 로그/쿼리 실시간 전송 | SSE로 DNS 쿼리 / 접속 로그 / 시스템 로그 라이브 스트림 | `api/server.go` |

---

## 🔌 REST API 한눈에 보기

| 도메인 | 주요 엔드포인트 |
|--------|------------------|
| 인증 | `POST /api/auth/login` · `GET /api/auth/check` |
| 대시보드 | `GET /api/dashboard` |
| DHCP | `GET /api/dhcp/leases` · `/pool` · `/static-leases` (GET/POST/DELETE) |
| DNS | `GET /api/dns/stats` · `/querylog` · `/cache/stats` · `/blocker/stats` · `POST /blocker/reload` · `/blocker/whitelist` (GET/POST/DELETE) |
| NAT | `GET·POST·DELETE /api/nat/port-forwards` |
| 네트워크 | `GET /api/network/wan` · `/lan` |
| 시스템 | `GET /api/system/uptime` · `/config` · `/logs` |
| DDNS | `GET /api/ddns/status` · `POST /update` · `POST /config` |
| 모니터 | `GET /api/monitor/access-log` · `/stats` · `/traffic` · `/connections` |
| SSE | `GET /api/sse/dns-querylog` · `/access-log` · `/system-logs` |

---

## 🖥 주요 화면

### 로그인
비밀번호 기반 인증. 인증되지 않은 접근은 모두 로그인 화면으로 리다이렉트됩니다.

![로그인](docs/screenshots/login.png)

### 대시보드
WAN IP·활성 임대 수·DNS 질의 수·차단율을 통계 카드로 요약하고, **시간대별 질의 추이(Area)**, **차단 vs 허용 비율(Pie)**, 상위 차단 도메인·클라이언트(Bar) 차트를 제공합니다.

![대시보드](docs/screenshots/dashboard.png)

### DHCP
활성 임대 / 고정 임대 / 풀 설정 탭. 고정 임대 추가·삭제를 지원합니다.

![DHCP](docs/screenshots/dhcp.png)

### DNS
질의 로그(검색·필터) / 통계(캐시·차단) / 차단 목록 / 화이트리스트 탭. 광고 차단 효과와 캐시 히트율을 확인할 수 있습니다.

![DNS](docs/screenshots/dns.png)

### 포트포워딩 · 네트워크
포트포워딩 규칙(이름·프로토콜·외부 포트·내부 대상) 관리, WAN/LAN 인터페이스 정보(IP·서브넷·게이트웨이·MAC) 조회.

![포트포워딩](docs/screenshots/port-forward.png)
![네트워크](docs/screenshots/network.png)

### 보안 모니터링
트래픽(호스트별 + 목적지 펼쳐보기) / 활성 연결 / **실시간 접속 모니터(SSE)** / 접속 로그 탭. 목적지에 국가·조직(GeoIP) 정보가 함께 표시됩니다.

![보안 모니터링](docs/screenshots/security.png)

### DDNS · 로그
DDNS 상태/설정(Cloudflare·DuckDNS·커스텀), 시스템 로그 및 DNS 질의 **실시간 스트림(SSE)**.

![DDNS](docs/screenshots/ddns.png)
![로그](docs/screenshots/logs.png)

---

## 💡 기술적 도전 & 어필 포인트

- **저수준 네트워킹 직접 제어** — `netlink`로 인터페이스 IP·기본 라우트를 설정하고, 전용 iptables 체인을 직접 관리. DHCP 할당 전 **ARP 프로브로 IP 충돌을 사전 탐지**해 중복 할당을 방지.
- **DNS 캐시 최적화** — `RWMutex`로 읽기 경합을 최소화한 TTL 캐시. 업스트림이 실패해도 **stale 캐시로 폴백**해 가용성을 유지.
- **외부 라이브러리 없는 실시간 연결 추적** — `/proc/net/nf_conntrack`을 직접 파싱해 호스트·목적지별 바이트 카운트를 집계.
- **이벤트 연동 설계** — WAN IP 변경이라는 단일 이벤트가 **DDNS 레코드 갱신과 포트포워딩 DNAT 재계산**으로 자연스럽게 전파되는 구조.
- **단일 바이너리 배포** — `go:embed`(`web/embed.go`)로 React 빌드 산출물을 바이너리에 내장해 별도 웹서버 없이 systemd로 배포.
- **동시성·안정성** — 공유 상태 전반에 `sync.RWMutex/Mutex` 적용, `context` 전파 기반 graceful shutdown, LAN 인터페이스 다운 시 자동 복구.

---

## 📂 프로젝트 구조

```
main.go        — 엔트리포인트, 서비스 부트스트랩
config.yml     — 라우터 설정 파일 (YAML, 원자적 저장)
nat/           — NAT, 포트포워딩 (iptables)
dhcp/          — DHCP 서버/클라이언트, IP 풀
dns/           — DNS 포워더, 캐시, 광고 차단, 쿼리 로그
ddns/          — DDNS 클라이언트 (Cloudflare/DuckDNS/커스텀)
monitor/       — 트래픽 모니터링, conntrack, GeoIP
network/       — 인터페이스 IP/라우트 설정 (netlink)
api/           — REST API + SSE 서버, 세션 인증
internal/      — 내부 패키지 (config, iface)
web/           — React 프론트엔드 (Vite + Ant Design)
  ├─ src/pages/        — 10개 화면 (Dashboard, DHCP, DNS, Security ...)
  ├─ src/components/   — 도메인별 차트·테이블·모달
  ├─ src/hooks/        — usePolling(폴링), useSSE(실시간), useAuth
  └─ embed.go          — go:embed dist/* (바이너리 내장)
```

---

## 🚀 빌드 & 실행

### 요구 사항

- Linux (netlink, iptables 사용)
- Go 1.26+
- Node.js 18+ (Web UI 빌드)
- root 권한

### 빌드

```bash
make build          # Web UI + Go 바이너리 통합 빌드
sudo ./home-router  # 실행 (root 권한 필요)
make deploy         # systemd 배포
```

### 설정

`config.yml`에서 WAN/LAN MAC 주소, DHCP 범위, DNS 업스트림, 포트포워딩 등을 설정합니다.

```yaml
network:
  wan:
    mac_address: "xx:xx:xx:xx:xx:xx"
  lan:
    mac_address: "xx:xx:xx:xx:xx:xx"
    subnet: "192.168.1.1/24"

dhcp:
  server:
    range_start: "192.168.1.3"
    range_end: "192.168.1.254"

dns:
  enabled: true
  upstream: ["1.1.1.1", "8.8.8.8"]
  blocklists:
    - "https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts"
```

### 개발

```bash
make dev-web   # Web UI 개발 서버
make dev-api   # Go API 개발 실행
```

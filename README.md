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
| **트래픽 모니터링** | 인바운드 접속·호스트별 트래픽 추적 | nftables로 WAN 방화벽 판정 수집, conntrack 기반 트래픽 집계, **국가별 실시간 지도**와 로컬 GeoIP, SQLite 이력 | `monitor/verdict_linux.go`, `monitor/traffic.go`, `monitor/geoip.go` |
| **[장애 추적](docs/health.md)** | Network와 System에서 회선·장치·서비스·시스템 장애 조회 | 링크 알림과 커널 로그, 구간별 응답 검사, 장애 시점의 지표와 복구 이력 | `internal/health`, `api/health.go` |
| **인증** | 대시보드 접근 보호 | LAN 전용 HTTPS, bcrypt 필수, Secure·HttpOnly 쿠키, 30분 유휴 및 24시간 절대 만료 | `api/middleware.go` |
| **실시간 스트리밍** | 로그/쿼리 실시간 전송 | SSE로 DNS 쿼리 / 접속 로그 / 시스템 로그 라이브 스트림 | `api/server.go` |

---

## 🔌 REST API 한눈에 보기

| 도메인 | 주요 엔드포인트 |
|--------|------------------|
| 인증 | `POST /api/auth/login` · `GET /api/auth/check` · `POST /api/auth/logout` |
| 대시보드 | `GET /api/dashboard` |
| DHCP | `GET /api/dhcp/leases` · `/pool` · `/static-leases` (GET/POST/DELETE) |
| DNS | `GET /api/dns/stats` · `/querylog` · `/cache/stats` · `/blocker/stats` · `POST /blocker/reload` · `/blocker/whitelist` (GET/POST/DELETE) |
| NAT | `GET·POST·DELETE /api/nat/port-forwards` |
| 네트워크 | `GET /api/network/wan` · `/lan` |
| 장애 추적 | `GET /api/health/summary` · `/history` · `/incidents` · `/incidents/{id}/context` |
| 시스템 | `GET /api/system/uptime` · `/config` · `/logs` |
| DDNS | `GET /api/ddns/status` · `POST /update` · `POST /config` |
| 모니터 | `GET /api/monitor/access-log` · `/stats` · `/traffic` · `/connections` · `/geo` · `/health` · `/outbound` |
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

[서비스별 광고 차단](docs/ad-filtering.md)은 **DNS → Blocklists**에서 관리합니다. 기존 설정에 `dns.ad_filters`가 없으면 카카오톡·다음과 네이버 필터를 기본으로 켭니다. 모든 내장 필터를 끄려면 `ad_filters: []`를 지정하세요. 일반 웹·앱 광고 필터는 선택 사항입니다.

질의 로그(검색·필터) / 통계(캐시·차단) / 차단 목록 / 화이트리스트 탭. 광고 차단 효과와 캐시 히트율을 확인할 수 있습니다.

![DNS](docs/screenshots/dns.png)

### 포트포워딩 · 네트워크
포트포워딩 규칙(이름·프로토콜·외부 포트·내부 대상) 관리, WAN/LAN 인터페이스 정보(IP·서브넷·게이트웨이·MAC) 조회.

![포트포워딩](docs/screenshots/port-forward.png)
![네트워크](docs/screenshots/network.png)

**Network → Incidents**에서 장애를 선택하면 단절과 복구 시각, 감지 당시의 경로 상태, 전후 지표, 서비스 로그를 확인할 수 있습니다. **System → Resources / Hardware / Runtime**에서 자원 사용량, 장치 오류와 수집기 상태를 점검하세요.

기존 설정에 `health`가 없어도 수집과 응답 검사가 켜집니다. 기본적으로 5초마다 `1.1.1.1`과 `8.8.8.8`에 ICMP를 보내며 응답이 없으면 TCP 443으로 확인합니다. 별도 검사 트래픽을 끄려면 `health.active_probes`를 `false`로 지정하세요. [점검 주기와 보관 정책](docs/health.md)을 참고하세요.

### 보안 모니터링

**Security → Overview**에서 미해결 경보와 수집 상태를 확인합니다. **Alerts**에서 경보의 근거를 검토하고 메모와 처리 사유를 남길 수 있습니다. [Phase 4 운영 및 검증 기록](docs/phase-4-operations.md)에 초기 규칙, 저장소, 점검과 복구 방법을 정리했습니다.

**Security → Traffic Map**에서 대한민국 중심의 세계지도와 동아시아 확대 보기를 전환할 수 있습니다. 청록색 실선은 WAN에서 관측한 새 연결 시도, 주황색 점선은 LAN 기기가 외부로 보낸 데이터의 증가량입니다. **예시 재생**은 가상 데이터로만 동작합니다. **실시간 복귀**를 누르면 실제 관측 화면으로 돌아옵니다.

![가상 트래픽으로 재생한 지도](docs/screenshots/traffic-map.png)

국가를 선택하면 1시간·24시간·7일 동안의 WAN 관측 수와 고유 IP, 상위 포트, 최근 10건을 확인할 수 있습니다. WAN 관측 이력과 Access Log는 방화벽 판정과 접속 결과를 구분합니다. TCP 연결이 확인되면 확인 시각을, 라우터의 OpenSSH 인증 성공까지 확인되면 인증 시각을 표시합니다. 포트 태그로 목록을 좁히거나 Access Log에서 이력을 더 조회할 수 있습니다. [수집 방식과 한계](docs/phase-3.md#wan-접속-결과)를 참고하세요.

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
internal/      — 내부 패키지 (config, iface, history)
web/           — React 프론트엔드 (Vite + Ant Design)
  ├─ src/pages/        — 10개 화면 (Dashboard, DHCP, DNS, Security ...)
  ├─ src/components/   — 도메인별 차트·테이블·모달
  ├─ src/hooks/        — usePolling(폴링), useSSE(실시간), useAuth
  └─ embed.go          — go:embed dist/* (바이너리 내장)
```

---

## 🚀 빌드 & 실행

### 요구 사항

- Linux, systemd, iptables와 iptables-restore, WAN/LAN 인터페이스 2개
- Go 1.26.1 이상과 Node.js 22 이상, npm
- 운영 시 root 권한. WAN 판정 수집에는 소켓 소유 테이블과 추적을 지원하는 nftables 커널 및 nftables 또는 iptables-nft 규칙이 필요합니다. 추적을 시작할 수 없으면 iptables LOG와 journalctl로 관측만 기록합니다. 송신량에는 바이트 집계가 활성화된 nf_conntrack 및 `/proc/net/nf_conntrack` 또는 `conntrack` 명령이 필요합니다.

### 프론트엔드 빌드 재사용

`make build`와 `make deploy`는 처음 한 번 웹 UI를 빌드하고 이후에는 프론트엔드 입력과 `web/dist` 파일의 SHA-256을 확인합니다. 소스·의존성·빌드 설정·환경 변수(`VITE_*`, `NODE_ENV`)가 같고 결과물이 온전하면 `npm ci`와 `npm run build`를 생략합니다. Go 빌드와 배포 전 설정 검사는 계속 실행됩니다. `web/.build.sha256`이 없거나 번들이 손상되면 다시 빌드합니다. 강제로 웹을 다시 빌드하려면 `make build-web`을 실행하세요.

### 신규 설치 및 업그레이드

```bash
make check
test -e config.yml || install -m 0600 config.example.yml config.yml
```

1. [설정 예시](config.example.yml)를 참고해 WAN/LAN MAC을 실제 장치 값으로 바꾸세요. LAN CIDR의 호스트 주소와 DHCP 게이트웨이, DNS와 관리 화면의 수신 주소를 일치시키세요.
2. 예시의 관리 화면은 꺼져 있습니다. 켜려면 `htpasswd -nBC 12 admin`을 실행하고 출력에서 `admin:` 다음의 bcrypt 해시 전체를 `web.password_hash`에 넣으세요. LAN에서 신뢰하는 인증서와 개인 키의 절대 경로를 `web.cert_file`과 `web.key_file`에 지정하고 `web.enabled: true`로 변경하세요. 접속 IP 또는 호스트명이 인증서 SAN에 포함되어야 합니다. 개인 키와 설정 파일은 소유자만 읽도록 관리하세요.
3. 기존 설치에서는 `/etc/home-router/config.yml`과 방화벽 규칙을 먼저 백업하고 운영 설정에 직접 변경을 반영하세요. 기존 와일드카드 수신 주소나 평문 HTTP는 사용할 수 없습니다. 커스텀 DDNS는 HTTPS 목적지의 호스트와 포트를 `ddns.allowed_hosts`에 등록하세요. [전환 점검 사항](docs/phase-3.md)도 확인하세요.

```bash
# 새 설치 기준. 기존 설치에서는 -config에 운영 설정 경로를 지정합니다.
sudo ./home-router -config config.yml -check
make deploy
sudo systemctl enable home-router
```

`-check`는 YAML과 설정값, 활성화된 웹 인증서와 키 쌍을 검사합니다. 장치·포트 가용성은 실행 시 확인합니다. `make deploy`는 기존 설정과 서비스 파일을 보존하며, 처음 배포할 때만 설정과 [systemd 서비스](deploy/home-router.service)를 설치합니다. 예시 주소는 `https://192.168.1.1:8443`입니다.

### 개발

`make dev-web`은 Vite 개발 서버를 엽니다. `VITE_ROUTER_URL`로 개발용 라우터 HTTPS 주소를 지정할 수 있습니다. Node가 해당 인증서를 신뢰해야 합니다. `make dev-api`는 실제 네트워크 설정까지 적용하므로 격리된 Linux 테스트 환경에서 실행하세요.

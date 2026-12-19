# 🏗 home-router 아키텍처

NIC 2개(WAN/LAN)를 꽂은 리눅스 PC를 가정용 공유기로 동작시키는 **단일 Go 바이너리**입니다.
외부 데몬(dnsmasq 등) 없이 NAT·DHCP·DNS·DDNS·트래픽 모니터링을 직접 구현하고,
React 관리 대시보드를 `go:embed`로 바이너리에 내장했습니다.

> GitHub에서는 아래 Mermaid 다이어그램이 자동으로 렌더링됩니다.

---

## 1. 전체 시스템 아키텍처

```mermaid
flowchart TB
    Internet([🌐 인터넷])
    Clients([💻 LAN 클라이언트])
    WebUI([🖥 React 대시보드])

    subgraph Router["🛜 home-router (단일 Go 바이너리)"]
        direction TB
        WANc["DHCP 클라이언트<br/>WAN IP 획득·갱신"]
        NAT["NAT / 포트포워딩<br/>iptables MASQUERADE·DNAT"]
        NET["network / iface<br/>netlink IP·라우트"]
        DHCPs["DHCP 서버<br/>풀·고정임대·ARP충돌탐지"]
        DNSs["DNS 서버<br/>캐시·광고차단·쿼리로그"]
        DDNS["DDNS 클라이언트<br/>CF·DuckDNS·웹훅"]
        MON["Monitor<br/>conntrack·GeoIP"]
        API["api: REST + SSE<br/>세션 인증 · go:embed dist"]
    end

    Internet <-->|WAN| WANc
    WANc --> NET
    NAT <--> Internet
    Clients <-->|LAN| NAT
    Clients -->|IP 할당| DHCPs
    Clients -->|이름 질의| DNSs
    DNSs <-->|업스트림 포워딩| Internet
    DDNS -->|레코드 갱신| Internet
    MON -.관측.- NAT

    API --- DHCPs & DNSs & NAT & DDNS & MON
    WebUI <-->|HTTP/JSON · SSE| API
```

LAN 클라이언트는 **DHCP 서버**로 IP를, **DNS 서버**로 이름 해석을 받고, 모든 외부 트래픽은 **NAT**를 거쳐 인터넷으로 나갑니다. 모든 구성요소는 **REST API + SSE**로 노출되어 React 대시보드에서 실시간 조회·제어됩니다.

---

## 2. 부트스트랩 순서 (`main.go`)

서비스는 의존성 순서대로 순차 기동되고, 장기 실행 컴포넌트는 goroutine으로 띄워집니다.
모두 하나의 `context`를 공유해 `SIGINT/SIGTERM` 시 graceful shutdown 됩니다.

```mermaid
flowchart LR
    A["[1] config 로드<br/>internal/config"] --> B["[2] LAN IP 설정<br/>network.SetIP · 풀 생성"]
    B --> C["[3] NAT 활성화<br/>nat.Enable · 포트포워딩"]
    C --> D["[4] DNS 서버 (go)<br/>Blocker+Cache+QueryLog"]
    D --> E["[5] DHCP 서버 (go)<br/>인터페이스 복구 루프"]
    E --> F["DDNS·Monitor 생성<br/>conntrack acct"]
    F --> G["[6] Web/API 서버 (go)<br/>컴포넌트 주입"]
    G --> H["[7] DHCP 클라이언트<br/>WAN IP 이벤트 루프"]
```

---

## 3. 핵심: "WAN IP 변경" 단일 이벤트의 부채꼴 전파

`main.go`의 `for lease := range client` 루프가 DHCP 클라이언트로부터 새 WAN IP를 받을 때마다
**하나의 이벤트가 4곳으로 전파**됩니다. 같은 IP면 갱신을 건너뛰어 불필요한 규칙 재작성을 막습니다.

```mermaid
flowchart TB
    C["DHCP 클라이언트<br/>새 WAN IP 수신"] --> Q{"이전 IP와<br/>동일한가?"}
    Q -->|동일| Skip["갱신 건너뜀<br/>(규칙 재작성 방지)"]
    Q -->|변경됨| Fan(("이벤트 전파"))
    Fan --> N["network<br/>SetIP + 기본 라우트"]
    Fan --> T["nat<br/>Disable→Enable<br/>DNAT 재계산"]
    Fan --> A["apiServer<br/>SetWANIP (UI 반영)"]
    Fan --> D["ddnsMgr<br/>UpdateIP (외부 DNS)"]
```

---

## 4. DNS 질의 처리 흐름

```mermaid
flowchart TB
    Q["LAN 클라이언트 DNS 질의"] --> Block{"blocklist<br/>차단 도메인?"}
    Block -->|차단·화이트리스트 아님| Sink["0.0.0.0 응답<br/>(광고 차단)"]
    Block -->|허용| Cache{"캐시 HIT?<br/>(TTL 유효)"}
    Cache -->|HIT| Ret["캐시 응답"]
    Cache -->|MISS| Up["업스트림 포워딩"]
    Up -->|성공| Store["캐시 저장 + 응답"]
    Up -->|실패| Stale{"stale 캐시<br/>존재?"}
    Stale -->|있음| SR["stale 폴백 응답"]
    Stale -->|없음| Err["SERVFAIL"]
    Ret --> Log["쿼리 로그 + SSE 스트림"]
    Store --> Log
    SR --> Log
    Sink --> Log
```

---

## 5. 패키지 계층 구조

```mermaid
flowchart TB
    subgraph UI["프론트엔드"]
        WEB["web/ — React 19 + Vite + Ant Design<br/>go:embed dist/*"]
    end
    subgraph APP["애플리케이션 계층"]
        API2["api/ — REST + SSE + 세션 인증"]
    end
    subgraph DOM["도메인 서비스"]
        D1["dhcp"]
        D2["dns"]
        D3["nat"]
        D4["ddns"]
        D5["monitor"]
    end
    subgraph INFRA["저수준 인프라"]
        I1["network / internal/iface<br/>netlink"]
        I2["internal/config<br/>YAML 영속화"]
    end

    WEB --> API2
    API2 --> D1 & D2 & D3 & D4 & D5
    D1 & D3 --> I1
    DOM --> I2
```

---

## 패키지 역할 요약

| 계층 | 패키지 | 역할 | 저수준 기술 |
|------|--------|------|------------|
| L2/L3 | `network`, `internal/iface` | 인터페이스 IP·기본 라우트 설정, MAC으로 NIC 탐색 | `netlink` |
| NAT | `nat` | MASQUERADE + DNAT 포트포워딩, 헤어핀 NAT, MSS 클램핑 | 전용 `HOME-ROUTER` iptables 체인 |
| DHCP | `dhcp` | 서버(풀·고정임대·ARP 충돌탐지), 클라이언트(WAN IP) | `insomniacslk/dhcp` |
| DNS | `dns` | 업스트림 포워딩 + TTL 캐시(stale 폴백) + 광고차단 + 쿼리로그 | `miekg/dns` |
| DDNS | `ddns` | WAN IP 변경 시 외부 레코드 갱신 (Cloudflare/DuckDNS/웹훅) | HTTP |
| 모니터 | `monitor` | [WAN 방화벽 판정](phase-3.md#wan-방화벽-판정), conntrack 트래픽 집계, GeoIP | nftables 추적을 사용할 수 없으면 iptables LOG와 journalctl로 관측 |
| API | `api` | REST + SSE, bcrypt 세션 인증, 정적 서빙 | `net/http` |
| UI | `web` | React 19 + Vite + Ant Design, `go:embed dist/*` | — |

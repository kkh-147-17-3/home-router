# 서비스별 DNS 광고 차단

관리 화면의 **DNS → Blocklists → 서비스별 광고 차단**에서 필터를 켜거나 끕니다. 필터 이름 아래의 도메인 목록을 펼쳐 적용 대상을 확인할 수 있습니다. 변경 사항은 설정 저장에 성공한 뒤 새 DNS 질의부터 적용됩니다.

| 필터 | 설정 ID | 기본값 | 차단 범위 |
|---|---|---|---|
| 카카오톡 · 다음 | `kakao` | 켬 | 카카오 광고 요청과 일부 다음 광고·측정 호스트 |
| 네이버 | `naver` | 켬 | 네이버 광고 요청과 광고 이미지·동영상 호스트 |
| 일반 웹 · 앱 광고 | `general` | 끔 | 일부 Google 광고 서버 |

## 기존 설정으로 업그레이드

기존 `dns`에 `ad_filters`가 없으면 카카오와 네이버가 켜집니다. 기존 동작을 유지하려면 배포 전에 `dns` 아래에 `ad_filters: []`를 추가하세요. 세 필터를 모두 켜려면 다음 값을 사용합니다. 기존 `dns`의 다른 설정은 유지하세요.

```yaml
dns:
  ad_filters: [kakao, naver, general]
```

내장 필터는 추가 다운로드 없이 동작합니다. `dns.blocklists`로 지정한 hosts 파일 또는 도메인 목록과 합쳐 적용합니다. 브라우저용 콘텐츠 필터 문법은 지원하지 않습니다. 두 목록에 모두 포함된 주소는 한쪽을 꺼도 차단될 수 있습니다. **DNS → Whitelist**에 정확한 호스트를 등록하면 해당 주소와 그 하위 도메인이 허용됩니다.

## 확인 방법

공유기를 DNS로 사용 중인 기기에서 아래 질의를 실행하세요. 두 번째 인자는 실제 LAN 게이트웨이 IP로 바꾸세요.

```sh
nslookup -type=A serv.ds.kakao.com 192.168.1.1
nslookup -type=A gfp.veta.naver.com 192.168.1.1
```

- 해당 필터가 켜져 있고 허용 예외가 없으면 A 질의는 `0.0.0.0`, AAAA 질의는 `::`로 응답합니다. **DNS → Query Log**의 차단 항목과 실시간 DNS 로그에서 적용 필터를 확인하세요.
- 직접 질의는 차단되지만 앱 사용 시 로그가 없다면 기기의 자체 DNS·VPN·브라우저 보안 DNS 설정과 이전 DNS 캐시를 확인하세요. 앱이 기존 연결이나 저장된 광고를 재사용할 수도 있습니다. 차단 응답의 TTL은 300초입니다.
- 이 기능은 호스트 이름을 기준으로 작동합니다. 본영상과 같은 호스트를 쓰는 [유튜브 영상 광고](https://discourse.pi-hole.net/t/youtube-blocking/81964), 네이버 검색 결과에 포함된 광고, 앱에 내장된 배너나 빈 광고 영역은 남을 수 있습니다. `googlevideo.com`이나 `kakao.com`, `naver.com` 전체를 차단하면 정상 기능도 중단될 수 있습니다.

## 필터 근거와 관리

[내장 도메인 정의](../internal/adfilter/groups.go)는 [List-KR DNS](https://cdn.jsdelivr.net/npm/@list-kr/filterslists@latest/dist/filterslist-DNS.txt), [카카오 광고 호스트 사례](https://github.com/SecuredEevee/kakao_adblock), [네이버 광고 시스템 정보](https://decryptads.com/ad_system/gfp.veta.naver.com), [Google 광고용 네트워크 주소](https://developers.google.com/tag-platform/security/guides/csp)를 참고해 선별했습니다. 서비스가 주소를 바꾸면 차단 효과가 달라질 수 있습니다. 외부 목록 새로고침은 내장 목록을 변경하지 않습니다.

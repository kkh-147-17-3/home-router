// Older routers persisted these messages as text. Only match known system
// templates. Never rewrite administrator notes, logs or stored records.
const messages = new Map([
  ['포워딩 변경과 복구 모두 실패', 'Port forwarding change and rollback both failed'],
  ['포워딩 적용 또는 저장 실패', 'Could not apply or save port forwarding'],
  ['같은 세션에서 포워딩 내부 대상 교체', 'Port forwarding target changed in the same session'],
  ['새 포워딩 규칙 적용', 'New port forwarding rule applied'],
  ['이벤트 저장 장애 또는 누락', 'Event storage failed or events were lost'],
  ['수집기 중단 지속', 'Collector remains offline'],
  ['광고 필터 해제', 'Ad filter disabled'],
  ['WAN 주소와 DDNS 성공 주소 불일치', 'WAN address differs from the last successful DDNS update'],
  ['처음 확인된 DHCP 임대', 'First DHCP lease for this device'],
  ['첫 WAN 관측 · 접속 결과 미확인', 'First WAN observation · Connection unconfirmed'],
  ['정상 상태 복구', 'Normal operation restored'],
])

export function alertText(text: string): string {
  const known = messages.get(text)
  if (known) return known
  return text
    .replace(/^(\d+)분 내 로그인 실패 (\d+)회 이상( 후 로그인 성공)?$/, (_, minutes, count, success) =>
      `Within ${minutes} min, at least ${count} failed login attempts` +
      (success ? ', followed by a successful login' : ''))
    .replace(/^(차단 목록|DDNS) 갱신 (\d+)회 연속 실패$/, (_, source, count) =>
      `${source === 'DDNS' ? source : 'Blocklist'} update failed ${count} times in a row`)
    .replace(/^(\d+)분 동안 서로 다른 서비스 (\d+)개 관측$/, 'In $1 min, $2 distinct services were observed')
    .replace(/^15분 DNS SERVFAIL ([\d.]+)% · 평소 ([\d.]+)%$/, 'DNS SERVFAIL over 15 min $1% · Baseline $2%')
    .replace(/^15분 추정 송신 ([\d.]+) MiB · 평소 ([\d.]+) MiB$/, 'Estimated outbound traffic over 15 min $1 MiB · Baseline $2 MiB')
}

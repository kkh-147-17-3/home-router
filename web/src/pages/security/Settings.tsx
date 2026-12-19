import { useState } from 'react'
import { Alert, Button, InputNumber, Modal, Space, Spin, Switch, Tag, App } from 'antd'
import { securityGet, securityPost } from '../../api/client'
import { usePolling } from '../../hooks/usePolling'
import { useSecurity } from './feed'

export const ruleNames: Record<string, string> = {
  login_failure: '로그인 반복 실패',
  suspicious_login: '반복 실패 후 로그인 성공',
  port_forward_change: '포워딩 공개 및 변경',
  port_forward_failure: '포워딩 적용 장애',
  collector_failure: '수집기 중단',
  storage_failure: '저장 장애와 누락',
  blocklist_failure: '차단 목록 갱신 실패',
  new_device: '신규 기기',
  wan_concentration: '외부 서비스 접근 집중',
  dns_anomaly: 'DNS 실패율 증가',
  traffic_anomaly: '기기별 추정 송신량 증가',
  ddns_failure: 'DDNS 갱신 이상',
  ad_filter_disabled: '광고 필터 해제',
}
const needs: Record<string, string> = {
  login_failure: '관리자 인증',
  suspicious_login: '관리자 인증',
  collector_failure: '수집 상태 점검',
  new_device: 'DHCP 임대',
  dns_anomaly: 'DNS',
  traffic_anomaly: 'WAN',
  wan_concentration: 'WAN',
  blocklist_failure: 'DNS',
  ad_filter_disabled: 'DNS',
  ddns_failure: 'DDNS',
}
type Params = { enabled: boolean; threshold: number; window: number; seconds: number }
type Rule = {
  id: string
  version: number
  effective: number
  params: Params
  lastAt: number
  falsePositives: number
  expected: number
}
const getRules = () => securityGet<{ items: Rule[]; defaults: Record<string, Params> }>('rules')
const format = (t: number) => (t ? new Date(t).toLocaleString('ko-KR') : '—')
const describe = (p: Params) =>
  [
    p.enabled ? '사용' : '중지',
    p.threshold ? '기준 ' + p.threshold : '',
    p.window ? p.window + '분' : '',
    p.seconds ? p.seconds + '초' : '',
  ]
    .filter(Boolean)
    .join(' · ')
export function Rules() {
  const { message } = App.useApp()
  const { data, error, refresh } = usePolling(getRules, 60000)
  const [edit, setEdit] = useState<Rule>()
  const [busy, setBusy] = useState(false)
  const [params, change] = useState<Params>()
  const { health } = useSecurity()
  async function save() {
    if (!edit || !params) return
    setBusy(true)
    try {
      await securityPost('rules/' + edit.id, { ...params, version: edit.version })
      setEdit(undefined)
      message.success('새 버전 적용 완료')
    } catch {
      message.error('설정값 또는 규칙 버전을 확인하세요.')
    } finally {
      setBusy(false)
      await refresh()
    }
  }
  if (error) return <Alert type="error" message="규칙 조회 실패" />
  if (!data) return <Spin />
  return (
    <div className="soc-panel">
      <h2>탐지 규칙</h2>
      <p>변경한 규칙은 새 기록부터 적용됩니다. 이전 경보에는 당시 기준이 남습니다.</p>
      {data.items.map((r) => {
        const component = health?.components?.[needs[r.id]]
        return (
          <div className="soc-rule" key={r.id}>
            <div>
              <b>{ruleNames[r.id]}</b>{' '}
              <Tag color={r.params.enabled ? 'green' : 'default'}>
                {r.params.enabled ? '사용' : '중지'}
              </Tag>
              <small>
                {needs[r.id] || '공유기'} · {r.version > 1 ? '관리자 설정' : '초기 설정'} v{r.version} ·{' '}
                {describe(r.params)}
              </small>
              {component && (!component.enabled || !component.running) && <small>입력 없음</small>}
              {['dns_anomaly', 'traffic_anomaly'].includes(r.id) && (
                <small>같은 시간대의 유효한 과거 표본 5개 이상 필요</small>
              )}
            </div>
            <div>
              최근 {format(r.lastAt)}
              <small>
                정상 활동 {r.expected} · 오탐 {r.falsePositives}
              </small>
            </div>
            <Button
              onClick={() => {
                setEdit(r)
                change(r.params)
              }}
            >
              편집
            </Button>
          </div>
        )
      })}
      <Modal
        title={edit && ruleNames[edit.id]}
        open={!!edit}
        onCancel={() => setEdit(undefined)}
        onOk={save}
        confirmLoading={busy}
        okText="새 버전 적용"
        cancelText="취소"
      >
        {edit && params && (
          <Space direction="vertical">
            <div>기존 {describe(edit.params)}</div>
            <div>기본 {describe(data.defaults[edit.id])}</div>
            <label>
              탐지 사용{' '}
              <Switch checked={params.enabled} onChange={(enabled) => change({ ...params, enabled })} />
            </label>
            {(['threshold', 'window', 'seconds'] as const)
              .filter((k) => edit.params[k] > 0)
              .map((k) => (
                <label key={k}>
                  {k === 'window'
                    ? '기간(분)'
                    : k === 'seconds'
                      ? '지속 시간(초)'
                      : edit.id === 'traffic_anomaly'
                        ? '최소 송신량(MiB)'
                        : edit.id === 'dns_anomaly'
                          ? '실패율 증가(%p)'
                          : edit.id === 'wan_concentration'
                            ? '서비스 수'
                            : '횟수'}{' '}
                  <InputNumber
                    min={1}
                    precision={0}
                    max={
                      k === 'window'
                        ? 60
                        : k === 'seconds'
                          ? 3600
                          : edit.id === 'traffic_anomaly'
                            ? 1048576
                            : 100
                    }
                    value={params[k]}
                    onChange={(v) => change({ ...params, [k]: v || 1 })}
                  />
                </label>
              ))}
            <Button onClick={() => change(data.defaults[edit.id])}>기본값 불러오기</Button>
            <b>변경 후 {describe(params)}</b>
          </Space>
        )}
      </Modal>
    </div>
  )
}
type Session = {
  id: string
  current: boolean
  ip: string
  created: number
  active: number
  expires: number
  idle: number
}
const getSessions = () => securityGet<Session[]>('sessions')
export function Sessions() {
  const { message } = App.useApp()
  const { data, error, refresh } = usePolling(getSessions, 10000)
  const [selected, setSelected] = useState<Session>()
  const [busy, setBusy] = useState(false)
  async function revoke() {
    if (!selected) return
    setBusy(true)
    try {
      const res = await securityPost<{ revoked: boolean; current: boolean; auditAvailable: boolean }>(
        'sessions/' + selected.id + '/revoke',
        { requestId: crypto.randomUUID() }
      )
      if (!res.auditAvailable) message.warning('감사 저장소를 확인하세요.')
      if (res.current) {
        location.assign('/login')
        return
      }
      message.info(res.revoked ? '세션을 종료했습니다.' : '이미 종료된 세션입니다.')
      await refresh()
    } catch {
      message.error('세션 종료에 실패했습니다.')
    } finally {
      setSelected(undefined)
      setBusy(false)
    }
  }
  if (error) return <Alert type="error" message="세션 조회 실패" />
  return (
    <div className="soc-panel">
      <h2>관리자 세션</h2>
      {!data && <Spin />}
      {data?.map((s) => (
        <div className="soc-rule" key={s.id}>
          <div>
            <b>{s.ip}</b> {s.current && <Tag color="green">현재 세션</Tag>}
            <small>
              참조 {s.id.slice(0, 8)} · 시작 {format(s.created)}
            </small>
          </div>
          <div>
            최근 활동 {format(s.active)}
            <small>
              유휴 만료 {format(s.idle)} · 최대 만료 {format(s.expires)}
            </small>
          </div>
          <Button danger onClick={() => setSelected(s)}>
            세션 종료
          </Button>
        </div>
      ))}
      <Modal
        open={!!selected}
        title="세션을 종료할까요?"
        okText="종료"
        cancelText="취소"
        okButtonProps={{ danger: true }}
        onOk={revoke}
        confirmLoading={busy}
        onCancel={() => setSelected(undefined)}
      >
        {selected && (
          <p>
            {selected.ip} · {format(selected.created)}{' '}
            {selected.current && '현재 화면에서도 로그아웃됩니다.'}
          </p>
        )}
      </Modal>
    </div>
  )
}

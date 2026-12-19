import { useEffect, useState, useRef, useCallback } from 'react'
import { useSearchParams, Link } from 'react-router-dom'
import { Alert, Button, Empty, Input, Select, Space, Spin, Tag, Timeline, App } from 'antd'
import { isAxiosError } from 'axios'
import { securityGet, securityPost } from '../../api/client'
import { usePolling } from '../../hooks/usePolling'
import { useSecurity, type Incident } from './feed'
import { ruleNames } from './Settings'

type EventRow = {
  eventId: string
  observedAt: number
  kind: string
  peerIp?: string
  country?: string
  target?: string
  service?: string
  outcome?: string
  sessionRef?: string
  device?: string
  before?: string
  after?: string
  apply?: string
  save?: string
  rollback?: string
  count?: number
}
type Detail = Incident & {
  evidence: { eventId: string; at: number; role: string; availability: string; summary: EventRow }[]
  context?: { data: EventRow }[]
  related: { data: EventRow }[]
  history: {
    at: number
    action: string
    note: string
    status: string
    revision: number
    actor: string
    ruleId: string
    ruleVersion: number
  }[]
  params: Record<string, number | boolean>
}
const statuses: Record<string, string> = {
  open: '미해결',
  new: '신규',
  investigating: '조사 중',
  expected: '정상 활동',
  resolved: '해결',
  false_positive: '오탐',
}
export const levels: Record<string, string> = {
  critical: '긴급',
  high: '높음',
  medium: '주의',
  low: '낮음',
}
export const date = (t: number) => (t ? new Date(t).toLocaleString('ko-KR') : '—')
export function Severity({ level }: { level: string }) {
  return <span className={'soc-level ' + level}>{levels[level] || level}</span>
}
export function IncidentList({ items }: { items: Incident[] }) {
  return (
    <>
      {!items.length && <Empty description="조건에 맞는 경보가 없습니다" />}
      {items.map((a) => (
        <Link className="soc-incident" key={a.id} to={'/security/alerts/' + a.id}>
          <Severity level={a.severity} />
          <div>
            <strong>{a.reason}</strong>
            <small>
              {a.target} · 근거 {a.evidenceCount}건 · {date(a.lastAt)}
            </small>
          </div>
          <Tag>{statuses[a.status]}</Tag>
        </Link>
      ))}
    </>
  )
}

function EventLine({ e }: { e: EventRow }) {
  return (
    <div className="soc-event">
      <small>{date(e.observedAt)}</small>
      <b>{e.kind}</b>{' '}
      {[e.peerIp, e.country, e.service, e.target, e.device, e.outcome].filter(Boolean).join(' · ')}
      {(e.before || e.after) && (
        <div>
          {e.before || '—'} → {e.after || '—'}
        </div>
      )}
      {e.apply && (
        <div>
          적용 {e.apply} · 저장 {e.save} · 복구 {e.rollback}
        </div>
      )}
      {!!e.count && <span> · {e.count}</span>}
    </div>
  )
}
type Page<T> = { items: T[]; nextCursor: string; partial?: boolean; auditDays?: number }
export function Journal({ events }: { events: boolean }) {
  const [params, setParams] = useSearchParams()
  const search = params.toString()
  const [input, setInput] = useState(() => Object.fromEntries(params))
  useEffect(() => setInput(Object.fromEntries(new URLSearchParams(search))), [search])
  const path = events ? 'events' : 'alerts'
  const get = useCallback(
    () =>
      securityGet<Page<Incident | EventRow>>(path, {
        ...(!events ? { status: 'open' } : {}),
        ...Object.fromEntries([...new URLSearchParams(search)].filter(([, v]) => v !== 'all')),
        ...(new URLSearchParams(search).get('status') === 'all' ? { status: '' } : {}),
      }),
    [path, search, events]
  )
  const { data, loading, error, refresh, updated } = usePolling(get, 60000)
  const { tick } = useSecurity()
  const [seen, setSeen] = useState(tick)
  const apply = (changes: Record<string, string>) => {
    const next = { ...input, ...changes }
    delete next.cursor
    setParams(Object.fromEntries(Object.entries(next).filter(([, v]) => v !== '')))
  }
  const select = (key: string, label: string, choices: Record<string, string>, def = '') => (
    <Select
      aria-label={label}
      style={{ minWidth: 126 }}
      value={input[key] ?? def}
      onChange={(v) => setInput({ ...input, [key]: v })}
      options={[
        { value: 'all', label: label + ' 전체' },
        ...Object.entries(choices).map(([value, label]) => ({ value, label })),
      ]}
    />
  )
  return (
    <div className="soc-panel">
      <div className="soc-heading">
        <h2>{events ? '통합 이벤트' : '보안 경보함'}</h2>
        <Button
          onClick={() => {
            void refresh()
            setSeen(tick)
          }}
        >
          {seen !== tick ? '새 변경 확인' : '새로고침'}
        </Button>
      </div>
      <form
        className="soc-filters"
        onSubmit={(e) => {
          e.preventDefault()
          apply({})
        }}
      >
        {!events && (
          <>
            {select('status', '상태', statuses, 'open')}
            {select('severity', '위험도', levels, 'all')}
            {select('rule', '규칙', ruleNames, 'all')}
          </>
        )}
        {(events
          ? ['kind', 'ip', 'device', 'service', 'country', 'result', 'eventId']
          : ['country']
        ).map((k) => (
          <Input
            key={k}
            style={{ width: 140 }}
            allowClear
            placeholder={
              (
                {
                  kind: '종류',
                  ip: '출발지 IP',
                  device: '기기 참조',
                  service: '서비스',
                  country: '국가 코드',
                  result: '결과',
                  eventId: '이벤트 ID',
                } as Record<string, string>
              )[k]
            }
            value={input[k] || ''}
            onChange={(e) =>
              setInput({
                ...input,
                [k]: k === 'country' ? e.target.value.toUpperCase() : e.target.value,
              })
            }
          />
        ))}
        <Select
          aria-label="기간"
          value={input.from ? 'custom' : 'all'}
          options={[
            { value: 'all', label: '전체 기간' },
            ...(input.from ? [{ value: 'custom', label: date(+input.from) + ' 이후' }] : []),
            { value: '24', label: '최근 24시간' },
            { value: '168', label: '최근 7일' },
            { value: '720', label: '최근 30일' },
          ]}
          onChange={(v) => {
            if (v !== 'custom')
              setInput({
                ...input,
                from: v === 'all' ? '' : String(Date.now() - Number(v) * 3600000),
                to: '',
              })
          }}
        />
        <Button type="primary" htmlType="submit">
          검색
        </Button>
        <Button
          onClick={() => {
            setInput({})
            setParams({})
          }}
        >
          초기화
        </Button>
      </form>
      {data?.partial && (
        <Alert type="warning" message="원본 저장소에 연결할 수 없어 감사 기록만 표시합니다." />
      )}
      {error && <Alert type="error" message="기록을 불러오지 못했습니다." />}
      {loading && <Spin />}
      {updated > 0 && (
        <small>
          조회 {date(updated)} {params.get('to') && ' · 종료 ' + date(Number(params.get('to')))}{' '}
          {events && data?.auditDays && ' · 감사 보관 ' + data.auditDays + '일'}
        </small>
      )}
      {data &&
        (events ? (
          <>
            {data.items.length === 0 && <Empty description="조건에 맞는 이벤트가 없습니다" />}
            {(data.items as EventRow[]).map((e) => (
              <EventLine key={e.eventId} e={e} />
            ))}
          </>
        ) : (
          <IncidentList items={data.items as Incident[]} />
        ))}
      <Space>
        {params.get('cursor') && <Button onClick={() => apply({})}>처음으로</Button>}
        {data?.nextCursor && (
          <Button onClick={() => setParams({ ...Object.fromEntries(params), cursor: data.nextCursor })}>
            다음 50건
          </Button>
        )}
      </Space>
    </div>
  )
}

export function Investigation({ id }: { id: string }) {
  const { message } = App.useApp()
  const [offset, setOffset] = useState(0)
  const fetchDetail = useCallback(() => securityGet<Detail>('alerts/' + id, { offset }), [id, offset])
  const { data: d, error, refresh } = usePolling(fetchDetail, 60000)
  const [note, setNote] = useState('')
  const [saving, setSaving] = useState(false)
  const [conflict, setConflict] = useState(false)
  const editing = useRef<number | undefined>(undefined)
  const request = useRef({ key: '', id: '' })
  const { sync } = useSecurity()
  async function submit(status?: string) {
    if (!d) return
    const revision = editing.current ?? d.revision
    const key = JSON.stringify([revision, status, note])
    if (key !== request.current.key) request.current = { key, id: crypto.randomUUID() }
    setSaving(true)
    try {
      await securityPost('alerts/' + id + (status ? '/status' : '/notes'), {
        revision,
        requestId: request.current.id,
        ...(status ? { status, reason: note } : { note }),
      })
      editing.current = undefined
      setNote('')
      setConflict(false)
      message.success('처리 이력을 저장했습니다')
      await refresh()
      sync()
    } catch (e) {
      if (isAxiosError(e) && e.response?.status === 409) {
        editing.current = undefined
        setConflict(true)
        await refresh()
      } else message.error('저장하지 못했습니다. 입력 내용을 확인하고 다시 시도하세요.')
    } finally {
      setSaving(false)
    }
  }
  if (error && !d) return <Alert type="error" message="경보를 불러오지 못했습니다." />
  if (!d) return <Spin />
  const closed = !['new', 'investigating'].includes(d.status)
  return (
    <>
      <Link to="/security/alerts">← 경보함</Link>
      <div className="soc-panel">
        <Space wrap>
          <Severity level={d.severity} />
          <Tag>{statuses[d.status]}</Tag>
          <span>
            {ruleNames[d.ruleId]} · v{d.ruleVersion}
          </span>
        </Space>
        <h2>{d.reason}</h2>
        <p>
          {d.target} · 탐지 {d.hits}회 · 보존 근거 {d.evidenceCount}건
        </p>
        <small>
          최초 {date(d.firstAt)} · 최근 {date(d.lastAt)}
        </small>
        <small>
          당시 기준 {d.params?.threshold ? ' · 임계값 ' + d.params.threshold : ''}
          {d.params?.window ? ' · ' + d.params.window + '분' : ''}
          {d.params?.seconds ? ' · ' + d.params.seconds + '초' : ''}
        </small>
      </div>
      <div className="soc-split">
        <div className="soc-panel">
          <h3>근거 타임라인</h3>
          <Timeline
            items={d.evidence.map((v) => ({
              children: (
                <>
                  <Tag>
                    {
                      (
                        {
                          trigger: '직접 근거',
                          evidence: '관련 기록',
                          promotion: '위험도 상승',
                          observation: '후속 관측',
                          recovery: '자동 복구',
                        } as Record<string, string>
                      )[v.role]
                    }
                  </Tag>
                  {v.availability === 'available' ? (
                    <Link to={'/security/events?eventId=' + v.eventId}>원본 조회</Link>
                  ) : v.availability === 'expired' ? (
                    '원본 만료'
                  ) : (
                    '저장소 연결 실패'
                  )}
                  <EventLine e={v.summary} />
                </>
              ),
            }))}
          />
          <Space>
            {offset > 0 && <Button onClick={() => setOffset(offset - 50)}>이전</Button>}
            {offset + 50 < d.evidenceCount && (
              <Button onClick={() => setOffset(offset + 50)}>다음 근거</Button>
            )}
          </Space>
          {!!d.context?.length && (
            <>
              <h3>같은 IP에서 제한된 로그인 요청</h3>
              <small>실패 횟수에서 제외합니다. 같은 IP만으로 사용자를 확인할 수 없습니다.</small>
              {d.context.map(({ data }) => (
                <EventLine key={data.eventId} e={data} />
              ))}
            </>
          )}
          {!!d.related.length && (
            <>
              <h3>같은 세션의 후속 기록</h3>
              {d.related.map(({ data }) => (
                <EventLine key={data.eventId} e={data} />
              ))}
            </>
          )}
          {d.evidence.some((v) => v.summary.sessionRef) && (
            <Link to="/security/sessions">현재 관리자 세션 확인</Link>
          )}
        </div>
        <div className="soc-panel">
          <h3>조사 및 처리</h3>
          {conflict && (
            <Alert
              type="warning"
              showIcon
              message="다른 변경이 먼저 저장됐습니다. 새 이력을 검토하세요."
            />
          )}
          <Input.TextArea
            rows={4}
            maxLength={1000}
            value={note}
            onChange={(e) => {
              editing.current = e.target.value ? (editing.current ?? d.revision) : undefined
              setNote(e.target.value)
            }}
            placeholder="조사 메모 또는 종결 사유를 입력하세요."
          />
          <div className="soc-filters">
            <Button disabled={saving || !note.trim()} onClick={() => submit()}>
              메모 저장
            </Button>
            {d.status === 'new' && (
              <Button disabled={saving} type="primary" onClick={() => submit('investigating')}>
                조사 시작
              </Button>
            )}
            {!closed &&
              ['resolved', 'expected', 'false_positive'].map((st) => (
                <Button key={st} disabled={!note.trim() || saving} onClick={() => submit(st)}>
                  {statuses[st]} 처리
                </Button>
              ))}
          </div>
          <h3>처리 이력</h3>
          {d.history.map((h) => (
            <div className="soc-event" key={h.revision}>
              <b>
                {statuses[h.status]} · {h.action}
              </b>
              <small>
                {date(h.at)} · {h.actor ? '관리자 ' + h.actor.slice(0, 8) : '시스템'} · v{h.ruleVersion}
              </small>
              <div>{h.note}</div>
            </div>
          ))}
        </div>
      </div>
    </>
  )
}

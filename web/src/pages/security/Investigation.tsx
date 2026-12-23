import { useEffect, useState, useRef, useCallback } from 'react'
import { useSearchParams, Link } from 'react-router-dom'
import { Alert, Button, Empty, Input, Select, Space, Spin, Tag, Timeline, App } from 'antd'
import { isAxiosError } from 'axios'
import { securityGet, securityPost } from '../../api/client'
import { alertText } from '../../api/legacyAlerts'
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
  open: 'Open',
  new: 'New',
  investigating: 'Investigating',
  expected: 'Expected activity',
  resolved: 'Resolved',
  false_positive: 'False positive',
}
export const levels: Record<string, string> = {
  critical: 'Critical',
  high: 'High',
  medium: 'Medium',
  low: 'Low',
}
export const date = (t: number) => (t ? new Date(t).toLocaleString('en-GB') : '—')
export function Severity({ level }: { level: string }) {
  return <span className={'soc-level ' + level}>{levels[level] || level}</span>
}
export function IncidentList({ items }: { items: Incident[] }) {
  return (
    <>
      {!items.length && <Empty description="No matching alerts" />}
      {items.map((a) => (
        <Link className="soc-incident" key={a.id} to={'/security/alerts/' + a.id}>
          <Severity level={a.severity} />
          <div>
            <strong>{alertText(a.reason)}</strong>
            <small>
              {a.target} · Evidence {a.evidenceCount} · {date(a.lastAt)}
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
      {[e.peerIp, e.country, e.service, e.target, e.device, e.outcome && alertText(e.outcome)].filter(Boolean).join(' · ')}
      {(e.before || e.after) && (
        <div>
          {e.before || '—'} → {e.after || '—'}
        </div>
      )}
      {e.apply && (
        <div>
          Apply {e.apply} · Save {e.save} · Rollback {e.rollback}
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
  const select = (key: string, label: string, all: string, choices: Record<string, string>, def: string) => (
    <Select
      aria-label={label}
      style={{ minWidth: 136, maxWidth: '100%' }}
      value={input[key] ?? def}
      onChange={(v) => setInput({ ...input, [key]: v })}
      options={[
        { value: 'all', label: all },
        ...Object.entries(choices).map(([value, label]) => ({ value, label })),
      ]}
    />
  )
  return (
    <div className="router-panel soc-panel">
      <div className="soc-heading">
        <h2>{events ? 'Events' : 'Security alerts'}</h2>
        <Button
          onClick={() => {
            void refresh()
            setSeen(tick)
          }}
        >
          {seen !== tick ? 'Show changes' : 'Refresh'}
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
            {select('status', 'Status', 'All statuses', statuses, 'open')}
            {select('severity', 'Severity', 'All levels', levels, 'all')}
            {select('rule', 'Rule', 'All rules', ruleNames, 'all')}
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
                  kind: 'Event type',
                  ip: 'Source IP',
                  device: 'Device reference',
                  service: 'Service',
                  country: 'Country code',
                  result: 'Result',
                  eventId: 'Event ID',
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
          aria-label="Time range"
          value={input.from ? 'custom' : 'all'}
          options={[
            { value: 'all', label: 'All time' },
            ...(input.from ? [{ value: 'custom', label: 'Since ' + date(+input.from) }] : []),
            { value: '24', label: 'Last 24 hours' },
            { value: '168', label: 'Last 7 days' },
            { value: '720', label: 'Last 30 days' },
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
          Search
        </Button>
        <Button
          onClick={() => {
            setInput({})
            setParams({})
          }}
        >
          Reset
        </Button>
      </form>
      {data?.partial && (
        <Alert type="warning" message="Event storage is unavailable. Only audit records are shown." />
      )}
      {error && <Alert type="error" message="Could not load records." />}
      {loading && <Spin />}
      {updated > 0 && (
        <small>
          Updated {date(updated)} {params.get('to') && ' · Until ' + date(Number(params.get('to')))}{' '}
          {events && data?.auditDays && ' · Audit retention ' + data.auditDays + ' days'}
        </small>
      )}
      {data &&
        (events ? (
          <>
            {data.items.length === 0 && <Empty description="No matching events" />}
            {(data.items as EventRow[]).map((e) => (
              <EventLine key={e.eventId} e={e} />
            ))}
          </>
        ) : (
          <IncidentList items={data.items as Incident[]} />
        ))}
      <Space>
        {params.get('cursor') && <Button onClick={() => apply({})}>First page</Button>}
        {data?.nextCursor && (
          <Button onClick={() => setParams({ ...Object.fromEntries(params), cursor: data.nextCursor })}>
            Next 50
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
      message.success('Alert history saved')
      await refresh()
      sync()
    } catch (e) {
      if (isAxiosError(e) && e.response?.status === 409) {
        editing.current = undefined
        setConflict(true)
        await refresh()
      } else message.error('Could not save changes. Check your entry and try again.')
    } finally {
      setSaving(false)
    }
  }
  if (error && !d) return <Alert type="error" message="Could not load the alert." />
  if (!d) return <Spin />
  const closed = !['new', 'investigating'].includes(d.status)
  return (
    <>
      <Link to="/security/alerts">← Alerts</Link>
      <div className="router-panel soc-panel">
        <Space wrap>
          <Severity level={d.severity} />
          <Tag>{statuses[d.status]}</Tag>
          <span>
            {ruleNames[d.ruleId]} · v{d.ruleVersion}
          </span>
        </Space>
        <h2>{alertText(d.reason)}</h2>
        <p>
          {d.target} · Detections {d.hits} · Retained evidence {d.evidenceCount}
        </p>
        <small>
          First seen {date(d.firstAt)} · Last seen {date(d.lastAt)}
        </small>
        <small>
          Rule at detection {d.params?.threshold ? ' · Threshold ' + d.params.threshold : ''}
          {d.params?.window ? ' · ' + d.params.window + ' min' : ''}
          {d.params?.seconds ? ' · ' + d.params.seconds + ' s' : ''}
        </small>
      </div>
      <div className="soc-split">
        <div className="router-panel soc-panel">
          <h3 className="router-heading">Evidence timeline</h3>
          <Timeline
            items={d.evidence.map((v) => ({
              children: (
                <>
                  <Tag>
                    {
                      (
                        {
                          trigger: 'Trigger',
                          evidence: 'Related event',
                          promotion: 'Escalation',
                          observation: 'Follow-up',
                          recovery: 'Automatic recovery',
                        } as Record<string, string>
                      )[v.role]
                    }
                  </Tag>
                  {v.availability === 'available' ? (
                    <Link to={'/security/events?eventId=' + v.eventId}>View original</Link>
                  ) : v.availability === 'expired' ? (
                    'Original expired'
                  ) : (
                    'Storage unavailable'
                  )}
                  <EventLine e={v.summary} />
                </>
              ),
            }))}
          />
          <Space>
            {offset > 0 && <Button onClick={() => setOffset(offset - 50)}>Previous</Button>}
            {offset + 50 < d.evidenceCount && (
              <Button onClick={() => setOffset(offset + 50)}>Next evidence</Button>
            )}
          </Space>
          {!!d.context?.length && (
            <>
              <h3 className="router-heading">Rate-limited login requests from this IP</h3>
              <small>These requests do not count as failures. A shared IP address alone cannot identify a user.</small>
              {d.context.map(({ data }) => (
                <EventLine key={data.eventId} e={data} />
              ))}
            </>
          )}
          {!!d.related.length && (
            <>
              <h3 className="router-heading">Later events in this session</h3>
              {d.related.map(({ data }) => (
                <EventLine key={data.eventId} e={data} />
              ))}
            </>
          )}
          {d.evidence.some((v) => v.summary.sessionRef) && (
            <Link to="/security/sessions">View active admin sessions</Link>
          )}
        </div>
        <div className="router-panel soc-panel">
          <h3 className="router-heading">Investigation</h3>
          {conflict && (
            <Alert
              type="warning"
              showIcon
              message="Someone else saved changes first. Review the latest history."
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
            placeholder="Add an investigation note or a reason for closing the alert"
          />
          <div className="soc-filters">
            <Button disabled={saving || !note.trim()} onClick={() => submit()}>
              Save note
            </Button>
            {d.status === 'new' && (
              <Button disabled={saving} type="primary" onClick={() => submit('investigating')}>
                Investigate
              </Button>
            )}
            {!closed &&
              ['resolved', 'expected', 'false_positive'].map((st) => (
                <Button key={st} disabled={!note.trim() || saving} onClick={() => submit(st)}>
                  {st === 'resolved' ? 'Resolve' : 'Mark as ' + statuses[st].toLowerCase()}
                </Button>
              ))}
          </div>
          <h3 className="router-heading">Alert history</h3>
          {d.history.map((h) => (
            <div className="soc-event" key={h.revision}>
              <b>
                {statuses[h.status]} · {h.action}
              </b>
              <small>
                {date(h.at)} · {h.actor ? 'Admin ' + h.actor.slice(0, 8) : 'System'} · v{h.ruleVersion}
              </small>
              <div>{h.actor ? h.note : alertText(h.note)}</div>
            </div>
          ))}
        </div>
      </div>
    </>
  )
}

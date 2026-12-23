import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { Link, NavLink } from 'react-router-dom'
import { ReloadOutlined, ArrowRightOutlined } from '@ant-design/icons'
import { Button } from 'antd'
import { usePolling } from '../../hooks/usePolling'
import { getHealth, getIncidents } from '../../api/client'
import type { HealthData, HealthIncident } from '../../api/health'
import PageHeader from '../../design-system/PageHeader'
import RouteTabs from '../../design-system/RouteTabs'
import './health.css'

const clock = new Intl.DateTimeFormat('en-GB', { timeStyle: 'medium', hour12: false })
const day = new Intl.DateTimeFormat('en-GB', { month: 'short', day: '2-digit' })
export const time = (at: number) => (at > 0 ? clock.format(at) : '—')
export const date = (at: number) => (at > 0 ? day.format(at) + ' · ' + time(at) : '—')
export const precise = (at: number) => time(at) + '.' + String(at % 1000).padStart(3, '0')
export const qty = (value?: number, suffix = '', digits = 2) =>
  value != null && Number.isFinite(value) && value >= 0
    ? value.toLocaleString('en-US', { maximumFractionDigits: digits }) + suffix
    : '—'
export const bytes = (n: number) => {
  if (n == null || n < 0) return '—'
  const i = Math.min(4, Math.floor(Math.log2(Math.max(1, n)) / 10))
  return qty(n / 1024 ** i, ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i], 1)
}
export const duration = (ms: number) => {
  if (ms < 0) return '—'
  if (ms < 60000) return qty(ms / 1000, ' s', 3)
  const min = Math.floor(ms / 60000)
  if (min < 60) return `${min}m ${Math.floor(ms / 1000) % 60}s`
  return `${min >= 1440 ? Math.floor(min / 1440) + 'd ' : ''}${Math.floor(min / 60) % 24}h ${min % 60}m`
}
export const percent = (used: number, total: number) =>
  total > 0 && used >= 0 && used <= total ? (100 * used) / total : -1

export function Badge({ state, children }: { state?: string; children?: ReactNode }) {
  const display: Record<string, string> = {
    ok: 'OK',
    failed: 'Failed',
    pending: 'Checking',
    open: 'Open',
    recovered: 'Recovered',
    interrupted: 'Unverified',
    event: 'Event',
    unknown: 'Unknown',
    critical: 'Critical',
    warning: 'Warning',
    info: 'Info',
  }
  return (
    <span className="hl-badge" data-state={state || 'unknown'}>
      {children ?? display[state || 'unknown'] ?? state}
    </span>
  )
}

export function Summary({ items }: { items: [string, ReactNode, ReactNode?][] }) {
  return (
    <dl className="router-panel hl-panel hl-kpis">
      {items.map(([label, value, note]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{value}</dd>
          {note != null && <small>{note}</small>}
        </div>
      ))}
    </dl>
  )
}

export function Details({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="hl-details">
      {items.map(([name, value]) => (
        <div key={name}>
          <dt>{name}</dt>
          <dd>{value === '' || value == null ? '—' : value}</dd>
        </div>
      ))}
    </dl>
  )
}

export function Panel({
  title,
  extra,
  children,
  note,
}: {
  title: string
  extra?: ReactNode
  children: ReactNode
  note?: ReactNode
}) {
  return (
    <section className="router-panel hl-panel">
      <header className="hl-row">
        <h2 className="router-heading">{title}</h2>
        {extra}
      </header>
      {note && <p className="hl-note">{note}</p>}
      {children}
    </section>
  )
}

export function Checks({
  data,
  prefixes,
  title,
  extra,
}: {
  data: HealthData
  prefixes: string[]
  title: string
  extra?: ReactNode
}) {
  const list = Object.values(data.checks)
    .filter((c) => prefixes.some((prefix) => c.key === prefix || c.key.startsWith(prefix + '.')))
    .sort((a, b) => a.key.localeCompare(b.key))
  if (!list.length) return null
  return (
    <Panel title={title} extra={extra}>
      {list.map((c) => (
        <div className="hl-check" key={c.key}>
          <div>
            <strong>{c.label}</strong>
            <small>{c.detail}</small>
          </div>
          <div>
            <Badge state={c.status} />
            <small>{time(c.at)}</small>
          </div>
        </div>
      ))}
    </Panel>
  )
}

export function useHealthFeed() {
  const summary = usePolling(getHealth, 5000)
  const enabled = summary.data?.enabled
  const incidents = usePolling(
    useCallback(() => (enabled ? getIncidents() : Promise.resolve([])), [enabled]),
    60000
  )
  const revision = summary.data?.enabled ? summary.data.started + '/' + summary.data.revision : ''
  const reload = incidents.refresh
  // A quiet router does not need to resend up to 512 timelines every poll.
  useEffect(() => {
    if (revision) void reload()
  }, [revision, reload])
  return { summary, incidents, data: summary.data?.enabled && summary.data.at ? summary.data : null }
}
export type Feed = ReturnType<typeof useHealthFeed>

// Each mounted panel contributes its own request, preserving the selected
// chart range and filters when the page is refreshed.
type Refresh = () => Promise<void>
const PanelRequests = createContext<Set<Refresh> | null>(null)

export function usePanelPolling<T>(fetcher: () => Promise<T>, interval?: number) {
  const requests = useContext(PanelRequests)
  const result = usePolling(fetcher, interval)
  const refresh = result.refresh
  useEffect(() => {
    requests?.add(refresh)
    return () => {
      requests?.delete(refresh)
    }
  }, [requests, refresh])
  return result
}

type PageProps = { title: 'Network' | 'System'; tabs: string[][]; feed: Feed; children: ReactNode }
export function HealthPage({ title, tabs, feed, children }: PageProps) {
  const { summary, incidents, data } = feed
  const [requests] = useState(() => new Set<Refresh>())
  const [refreshing, setRefreshing] = useState(false)
  async function refreshPage() {
    if (refreshing) return
    setRefreshing(true)
    try {
      await Promise.all([
        summary.refresh(),
        incidents.refresh(),
        ...Array.from(requests, (refresh) => refresh()),
      ])
    } finally {
      setRefreshing(false)
    }
  }
  const base = '/' + title.toLowerCase()
  const stale = data && data.now - data.at > 16000
  const error = !!summary.error || !!stale
  return (
    <div className="router-page hl" lang="en" data-outdated={error}>
      <PageHeader title={title}>
        <div className="hl-update">
          {data && (
            <time className="hl-sample" dateTime={new Date(data.at).toISOString()} data-stale={error}>
              {error ? 'Last sample' : 'Updated'} {time(data.at)}
            </time>
          )}
          <Button icon={<ReloadOutlined />} loading={refreshing} aria-busy={refreshing} onClick={refreshPage}>
            Refresh
          </Button>
        </div>
      </PageHeader>
      <RouteTabs className="hl-nav" label={title + ' pages'}>
        {tabs.map(([path, label]) => (
          <NavLink end key={path} to={base + (path ? '/' + path : '')}>
            {label}
            {path === 'incidents' && !!data?.open && <b>{data.open}</b>}
          </NavLink>
        ))}
      </RouteTabs>
      {error && (
        <p className="hl-alert" role="alert">
          Current measurements unavailable. Any values below are from the last successful sample.
        </p>
      )}
      {summary.data?.enabled === false && (
        <p className="hl-message">
          Health monitoring is disabled. Enable <code>health.enabled</code> in the router configuration to
          collect measurements.
        </p>
      )}
      {!data && !error && summary.data?.enabled !== false && (
        <p role="status">Waiting for the first sample…</p>
      )}
      {data && !data.persistent && (
        <p className="hl-alert" role="alert">
          History storage unavailable. Current measurements are kept in memory.
        </p>
      )}
      {data && data.dropped > 0 && (
        <p className="hl-alert">
          History may be incomplete. {qty(data.dropped)} writes missed since startup.
        </p>
      )}
      {incidents.error && (
        <p className="hl-alert" role="alert">
          Incident history unavailable. Retrying automatically.
        </p>
      )}
      <PanelRequests.Provider value={requests}>{children}</PanelRequests.Provider>
    </div>
  )
}

export function incidentDuration(i: HealthIncident, now: number) {
  if (i.status === 'event' || i.status === 'interrupted') return '—'
  return duration(i.durationMs + (i.status === 'open' ? Math.max(0, now - i.last) : 0))
}

export function Recent({ feed, scope }: { feed: Feed; scope?: RegExp }) {
  const rows = feed.incidents.data?.filter((i) => !scope || scope.test(i.key)).slice(0, 5)
  return (
    <Panel
      title="Recent incidents"
      extra={
        <Link to="/network/incidents">
          View history <ArrowRightOutlined />
        </Link>
      }
    >
      {rows?.map((i) => (
        <Link key={i.id} className="hl-recent" to={'/network/incidents?id=' + i.id}>
          <span>
            <strong>{i.label}</strong>
            <small>
              {date(i.start)}
              {i.count > 1 ? ' · ×' + i.count : ''}
            </small>
          </span>
          <Badge state={i.status} />
        </Link>
      ))}
      {!rows?.length && !feed.incidents.error && (
        <p className="hl-note">
          {feed.incidents.loading ? 'Loading history…' : 'No incidents recorded in this view.'}
        </p>
      )}
    </Panel>
  )
}

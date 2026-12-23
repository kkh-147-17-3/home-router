import { useCallback, useState } from 'react'
import { Alert, Segmented, Spin, Tag } from 'antd'
import { Link, useLocation } from 'react-router-dom'
import { useSecurity, type Overview } from './feed'
import { usePolling } from '../../hooks/usePolling'
import { securityGet } from '../../api/client'
import { IncidentList, Investigation, Journal, Severity, date, levels } from './Investigation'
import { Sessions, Rules } from './Settings'
import TrafficMap from '../../components/monitor/TrafficMap'

function OverviewPage() {
  const [range, setRange] = useState('24h')
  const { summary, health, connected, tick } = useSecurity()
  const chart = usePolling(
    useCallback(() => securityGet<Overview>('overview', { range }), [range, tick]),
    60000
  )
  const buckets = range === '24h' ? 24 : range === '7d' ? 7 : 30
  const width = range === '24h' ? 3600000 : 86400000
  const report = chart.data
  const end = report ? Math.floor(report.asOf / 3600000) * 3600000 + 3600000 : 0
  const points = Array.from({ length: buckets }, (_, i) => {
    const from = end - width * (buckets - i)
    const rows = report?.trend?.filter((t) => t.at >= from && t.at < from + width) ?? []
    return {
      from,
      value: rows.reduce((n, v) => n + v.value, 0),
      partial: rows.length < width / 3600000 || rows.some((v) => v.coverage === 0),
    }
  })
  const peak = Math.max(1, ...points.map((p) => p.value))
  if (!summary) return <Spin />
  return (
    <>
      <div className="soc-heading">
        <h2>Security overview</h2>
        <small>
          {connected ? '● Live' : '○ Reconnecting'} · {date(summary.asOf)}
        </small>
      </div>
      <div className="soc-counts">
        {Object.keys(levels).map((level) => (
          <Link className="router-panel soc-panel" key={level} to={'/security/alerts?status=open&severity=' + level}>
            <Severity level={level} />
            <strong>{summary.counts.find((c) => c.severity === level)?.total || 0}</strong>
            <small>Open alerts</small>
          </Link>
        ))}
      </div>
      <div className="soc-split">
        <div className="router-panel soc-panel soc-map">
          <TrafficMap compact />
        </div>
        <div className="router-panel soc-panel soc-latest">
          <div className="soc-heading">
            <h3 className="router-heading">Recent alerts</h3>
            <Link to="/security/alerts?status=all">View all →</Link>
          </div>
          <IncidentList items={summary.latest} />
        </div>
      </div>
      <div className="soc-split">
        <div className="router-panel soc-panel">
          <div className="soc-heading">
            <h3 className="router-heading">New alerts</h3>
            <Segmented
              value={range}
              options={[
                { value: '24h', label: '24h' },
                { value: '7d', label: '7d' },
                { value: '30d', label: '30d' },
              ]}
              onChange={setRange}
            />
          </div>
          {chart.error ? (
            <Alert type="warning" message="Could not load alert totals" />
          ) : (
            <div className="soc-bars">
              {points.map((p) => {
                const label =
                  date(p.from) + ' · ' + p.value + (p.partial ? ' · Partial coverage' : '')
                return (
                  <Link
                    key={p.from}
                    title={label}
                    aria-label={label}
                    className={p.partial ? 'partial' : ''}
                    to={'/security/alerts?status=all&from=' + p.from + '&to=' + (p.from + width)}
                  >
                    <i style={{ height: Math.max(p.value ? 5 : 0, (p.value / peak) * 100) + '%' }} />
                  </Link>
                )
              })}
            </div>
          )}
          <small>
            {report && date(points[0].from) + ' – ' + date(report.asOf)} · Hatched bars include gaps in monitoring
          </small>
        </div>
        <div className="router-panel soc-panel">
          <h3 className="router-heading">Collector status</h3>
          {Object.entries(health?.components || {}).map(([name, c]) => (
            <details key={name}>
              <summary>
                {name}{' '}
                <Tag color={!c.enabled ? 'default' : c.running ? 'success' : 'error'}>
                  {!c.enabled ? 'Disabled' : c.running ? 'Healthy' : 'Stopped'}
                </Tag>
              </summary>
              <small>
                Checked {date(c.checked)} · Last healthy {date(c.lastOK)} · Dropped {c.dropped}
              </small>
            </details>
          ))}
          {health && (
            <small>
              Pending audit events {health.pending} · Dropped {health.dropped} · Pending analysis{' '}
              {health.lag < 0 ? 'Unknown' : health.lag}
              <br />
              Last write {date(health.lastWrite)}
            </small>
          )}
        </div>
      </div>
    </>
  )
}
export default function SecurityConsole({ page }: { page: string }) {
  const id = useLocation().pathname.split('/')[3]
  const { health, error } = useSecurity()
  if (page === 'sessions') return <Sessions />
  if (!health && !error) return <Spin />
  if (!health?.enabled)
    return (
      <Alert
        type="warning"
        message={error ? 'Could not check collector status.' : 'Security monitoring is disabled.'}
      />
    )
  return (
    <>
      {(error || !health.available) && (
        <Alert
          type="error"
          message="Check security event storage"
          description={
            'Storage or connection error · Last write ' +
            date(health.lastWrite) +
            ' · Dropped ' +
            (health.dropped ?? 'Unknown')
          }
        />
      )}
      {health.available &&
        (page === 'overview' ? (
          <OverviewPage />
        ) : page === 'rules' ? (
          <Rules />
        ) : page === 'alerts' && id ? (
          <Investigation key={id} id={id} />
        ) : (
          <Journal key={page} events={page === 'events'} />
        ))}
    </>
  )
}

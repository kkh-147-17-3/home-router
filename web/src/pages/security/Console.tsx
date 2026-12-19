import { useCallback, useState } from 'react'
import { Alert, Segmented, Spin, Tag, App } from 'antd'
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
        <h2>보안 관제</h2>
        <small>
          {connected ? '● 실시간 연결' : '○ 재연결 대기'} · {date(summary.asOf)}
        </small>
      </div>
      <div className="soc-counts">
        {Object.keys(levels).map((level) => (
          <Link className="soc-panel" key={level} to={'/security/alerts?status=open&severity=' + level}>
            <Severity level={level} />
            <strong>{summary.counts.find((c) => c.severity === level)?.total || 0}</strong>
            <small>미해결 경보</small>
          </Link>
        ))}
      </div>
      <div className="soc-split">
        <div className="soc-panel soc-map">
          <TrafficMap compact />
        </div>
        <div className="soc-panel soc-latest">
          <div className="soc-heading">
            <h3>최근 경보</h3>
            <Link to="/security/alerts?status=all">전체 보기 →</Link>
          </div>
          <IncidentList items={summary.latest} />
        </div>
      </div>
      <div className="soc-split">
        <div className="soc-panel">
          <div className="soc-heading">
            <h3>신규 경보 추이</h3>
            <Segmented
              value={range}
              options={[
                { value: '24h', label: '24시간' },
                { value: '7d', label: '7일' },
                { value: '30d', label: '30일' },
              ]}
              onChange={setRange}
            />
          </div>
          {chart.error ? (
            <Alert type="warning" message="집계 조회 실패" />
          ) : (
            <div className="soc-bars">
              {points.map((p) => {
                const label =
                  date(p.from) + ' · ' + p.value + '건' + (p.partial ? ' · 일부 기간 미수집' : '')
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
            {report && date(points[0].from) + ' – ' + date(report.asOf)} · 빗금은 수집 공백 포함
          </small>
        </div>
        <div className="soc-panel">
          <h3>수집 상태</h3>
          {Object.entries(health?.components || {}).map(([name, c]) => (
            <details key={name}>
              <summary>
                {name}{' '}
                <Tag color={!c.enabled ? 'default' : c.running ? 'green' : 'red'}>
                  {!c.enabled ? '꺼짐' : c.running ? '정상' : '중단'}
                </Tag>
              </summary>
              <small>
                점검 {date(c.checked)} · 마지막 정상 {date(c.lastOK)} · 누락 {c.dropped}건
              </small>
            </details>
          ))}
          {health && (
            <small>
              감사 대기 {health.pending}건 · 저장 누락 {health.dropped}건 · 분석 대기{' '}
              {health.lag < 0 ? '확인 불가' : health.lag + '건'}
              <br />
              최근 기록 {date(health.lastWrite)}
            </small>
          )}
        </div>
      </div>
    </>
  )
}
export default function SecurityConsole({ page }: { page: string }) {
  return (
    <App component={false}>
      <ConsoleBody page={page} />
    </App>
  )
}
function ConsoleBody({ page }: { page: string }) {
  const id = useLocation().pathname.split('/')[3]
  const { health, error } = useSecurity()
  if (page === 'sessions') return <Sessions />
  if (!health && !error) return <Spin />
  if (!health?.enabled)
    return (
      <Alert
        type="warning"
        message={error ? '수집 상태를 확인하지 못했습니다.' : '보안 관제가 비활성화되어 있습니다.'}
      />
    )
  return (
    <>
      {(error || !health.available) && (
        <Alert
          type="error"
          message="보안 기록 확인 필요"
          description={
            '저장소 또는 연결 오류 · 마지막 기록 ' +
            date(health.lastWrite) +
            ' · 누락 ' +
            (health.dropped ?? '미확인')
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

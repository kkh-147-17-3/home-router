import { useCallback, useId, useState } from 'react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  ReferenceArea,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { Button, DatePicker, Segmented, type DatePickerProps } from 'antd'
import type { HealthSeries, Sample, HealthIncident } from '../../api/health'
import { getHistory } from '../../api/client'
import { usePanelPolling } from './Common'
import { date, qty, time, Panel } from './Common'

const keys = {
  rtt: ['Round trip', 'var(--router-series)', ' ms'],
  jitter: ['Jitter', 'var(--router-series-warm)', ' ms'],
  loss: ['ICMP loss', 'var(--router-danger)', '%'],
  dns: ['DNS P95', 'var(--router-series-alt)', ' ms'],
  rx: ['Download', 'var(--router-series)', ' Mb/s'],
  tx: ['Upload', 'var(--router-series-alt)', ' Mb/s'],
  drops: ['RX drops', 'var(--router-series-warm)', ''],
  missed: ['RX missed', 'var(--router-series)', ''],
  flowRate: ['New LAN flows', 'var(--router-series)', ' /s'],
  cpu: ['CPU', 'var(--router-series-alt)', '%'],
  softIRQ: ['SoftIRQ', 'var(--router-series-warm)', '%'],
  memory: ['Memory', 'var(--router-series)', '%'],
  ct: ['Connections', 'var(--router-series-alt)', ''],
} as const
type Metric = keyof typeof keys
const chartGroups: Record<string, [string, Metric[]][]> = {
  overview: [['Response time', ['rtt', 'jitter']]],
  network: [
    ['Response time', ['rtt', 'jitter']],
    ['WAN throughput', ['rx', 'tx']],
    ['ICMP packet loss', ['loss']],
    ['DNS response time', ['dns']],
    ['WAN receive drops', ['drops', 'missed']],
    ['Connection tracking', ['ct']],
    ['New LAN connections', ['flowRate']],
  ],
  system: [
    ['CPU time', ['cpu', 'softIRQ']],
    ['Memory usage', ['memory']],
  ],
  incident: [
    ['Response time', ['rtt', 'dns']],
    ['WAN throughput', ['rx', 'tx']],
    ['System load', ['cpu', 'softIRQ', 'memory']],
    ['ICMP packet loss', ['loss']],
    ['WAN receive drops', ['drops', 'missed']],
    ['Connections', ['ct']],
    ['New LAN connections', ['flowRate']],
  ],
}

type PlotProps = { series: HealthSeries; metrics: Metric[]; sync: string; incident?: HealthIncident }
function Plot({ series, metrics, sync, incident }: PlotProps) {
  const id = useId().replace(/:/g, '')
  const points: Partial<Sample>[] = []
  let last = 0
  let any = false
  for (const raw of series.samples) {
    if (last && raw.at - last > Math.max(15000, series.interval * 2))
      points.push({ at: Math.floor((raw.at + last) / 2) })
    const p: Partial<Sample> = { at: raw.at }
    for (const key of metrics) {
      if (raw[key] >= 0) {
        p[key] = raw[key]
        any = true
      }
    }
    points.push(p)
    last = raw.at
  }
  const step = series.to - series.from >= 3600000
  return (
    <>
      <div className="hl-legend">
        {metrics.map((k) => (
          <span key={k}>
            <i style={{ background: keys[k][1] }} />
            {keys[k][0]}
            {keys[k][2] && ' (' + keys[k][2].trim() + ')'}
          </span>
        ))}
      </div>
      {!any ? (
        <p className="hl-empty">No measurements in this interval</p>
      ) : (
        <div className="hl-plot">
          <ResponsiveContainer width="100%" height="100%">
            <AreaChart data={points} syncId={sync} margin={{ top: 8, bottom: 0, left: 0, right: 28 }}>
              <defs>
                {metrics.map((k) => (
                  <linearGradient key={k} id={id + k} x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={keys[k][1]} stopOpacity=".22" />
                    <stop offset="100%" stopColor={keys[k][1]} stopOpacity=".015" />
                  </linearGradient>
                ))}
              </defs>
              <CartesianGrid stroke="var(--router-line)" vertical={false} strokeDasharray="4 3" />
              <XAxis
                type="number"
                scale="time"
                domain={[series.from, series.to]}
                dataKey="at"
                tickCount={6}
                tickFormatter={(v) => time(v).slice(0, step ? 5 : 8)}
                tickLine={false}
                minTickGap={24}
                axisLine={false}
                tickMargin={8}
                fontSize={11}
              />
              <YAxis
                domain={[0, (v: number) => Math.max(1, Math.ceil(v * 1.05))]}
                tickCount={4}
                width={45}
                tickFormatter={(v) => qty(v, '', 1)}
                tickLine={false}
                axisLine={false}
                fontSize={11}
              />
              <Tooltip
                isAnimationActive={false}
                labelFormatter={(v) => date(Number(v))}
                formatter={(value, name) => [
                  qty(Number(value), keys[name as Metric][2]),
                  keys[name as Metric][0],
                ]}
              />
              {incident &&
                incident.timeline.map((e, i) => {
                  const end = incident.timeline[i + 1]?.at ?? series.to
                  return e.state === 'open' && end - e.at > 3000 ? (
                    <ReferenceArea
                      key={i}
                      x1={Math.max(series.from, e.at)}
                      x2={Math.min(end, series.to)}
                      fill="var(--router-danger)"
                      fillOpacity={0.11}
                    />
                  ) : (
                    <ReferenceLine
                      key={i}
                      x={e.at}
                      stroke={e.state === 'recovered' ? 'var(--router-success)' : 'var(--router-danger)'}
                      strokeDasharray="4 3"
                    />
                  )
                })}
              {metrics.map((k) => (
                <Area
                  type="linear"
                  dataKey={k}
                  key={k}
                  stroke={keys[k][1]}
                  fill={'url(#' + id + k + ')'}
                  strokeWidth={1.9}
                  dot={points.length < 4}
                  activeDot={{ r: 4 }}
                  isAnimationActive={false}
                />
              ))}
            </AreaChart>
          </ResponsiveContainer>
        </div>
      )}
    </>
  )
}

export function useHistory(range: number, end: number | null, recent = false) {
  const load = useCallback(() => getHistory(range, end), [range, end])
  return usePanelPolling(load, end && !recent ? 300000 : range <= 3600000 ? 15000 : 60000)
}

export function History({
  view,
  incident,
  now,
}: {
  view: 'overview' | 'network' | 'system' | 'incident'
  incident?: HealthIncident
  now: number
}) {
  const sync = useId()
  const [minutes, setMinutes] = useState(view === 'overview' ? 15 : 60)
  const [end, setEnd] = useState<number | null>(null)
  const [draft, setDraft] = useState<DatePickerProps['value']>(null)
  // Open incidents follow router time. Never shade a future interval as an outage.
  let range = minutes * 60000
  let finish = end
  if (incident) {
    if (incident.status === 'open') {
      range = Math.min(86400000, Math.max(600000, Math.ceil((now - incident.start + 300000) / 60000) * 60000))
      finish = null
    } else {
      finish = Math.min(incident.start + 86100000, incident.last + 300000)
      range = finish - incident.start + 300000
    }
  }
  const result = useHistory(range, finish, !!incident && !!finish && finish > now)
  const series = result.data
  const custom = draft?.startOf('minute').valueOf() ?? NaN
  const controls = !incident ? (
    <div className="hl-controls">
      <Segmented
        options={[
          { label: '15m', value: 15 },
          { label: '1h', value: 60 },
          { label: '6h', value: 360 },
          { label: '24h', value: 1440 },
        ]}
        value={minutes}
        onChange={(n) => setMinutes(Number(n))}
      />
      {view !== 'overview' && (
        <>
          <label>
            Ending{' '}
            <DatePicker
              aria-label="End date and time"
              showTime={{ format: 'HH:mm' }}
              format="DD MMM YYYY HH:mm"
              disabledDate={(day) => day.startOf('day').valueOf() > now}
              value={draft}
              onChange={setDraft}
            />
          </label>
          <Button
            size="small"
            disabled={!Number.isFinite(custom) || custom > now || custom === end}
            onClick={() => setEnd(custom)}
          >
            Apply
          </Button>
          {end && (
            <Button
              size="small"
              onClick={() => {
                setDraft(null)
                setEnd(null)
              }}
            >
              Live
            </Button>
          )}
        </>
      )}
    </div>
  ) : null
  return (
    <section className="hl-history">
      {view !== 'overview' && (
        <header className="hl-row">
          <h2 className="router-heading">{incident ? 'Incident context' : 'Measurement history'}</h2>
          {controls}
        </header>
      )}
      {series && (
        <div className="hl-row hl-note">
          <span>
            {date(series.from)} – {date(series.to)} · {qty(series.measured)} samples
            {series.interval > 5000 ? ' · ' + series.interval / 1000 + 's peaks, drops summed' : ''}
          </span>
          {view !== 'system' && series.attempts > 0 && (
            <span>
              External checks passed {series.successes.toLocaleString('en-GB')} / {series.attempts.toLocaleString('en-GB')}{' '}
              ({qty((100 * series.successes) / series.attempts, '%')})
            </span>
          )}
        </div>
      )}
      {result.error && (
        <p className="hl-alert" role="alert">
          History request failed.{' '}
          <Button size="small" onClick={result.refresh}>
            Retry
          </Button>
        </p>
      )}
      {result.loading && <p role="status">Loading measurements…</p>}
      {series && !series.measured && (
        <p className="hl-message">
          No samples for this interval. Historical kernel events can predate monitoring.
        </p>
      )}
      {view === 'overview' && (!series || !series.measured) && controls}
      {series && series.measured > 0 && (
        <div className={view === 'overview' ? '' : 'hl-grid'}>
          {chartGroups[view].map(([title, metrics]) => (
            <Panel key={title} title={title} extra={view === 'overview' ? controls : null}>
              <Plot series={series} sync={sync} metrics={metrics} incident={incident} />
            </Panel>
          ))}
        </div>
      )}
    </section>
  )
}

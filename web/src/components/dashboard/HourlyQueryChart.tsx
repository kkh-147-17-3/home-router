import { useId } from 'react'
import {
  AreaChart, Area, XAxis, YAxis, CartesianGrid, Tooltip, ResponsiveContainer, ReferenceDot,
} from 'recharts'

interface Props {
  hourly: Record<string, number>
}

const axis = {
  axisLine: false,
  tickLine: false,
  tickMargin: 12,
  tick: { fill: 'var(--router-muted)', fontSize: 12 },
}

export default function HourlyQueryChart({ hourly }: Props) {
  const fillId = useId()
  const data = Array.from({ length: 24 }, (_, i) => ({
    hour: `${String(i).padStart(2, '0')}:00`,
    queries: hourly[i] ?? 0,
  }))
  const peak = data.reduce((max, row) => row.queries > max.queries ? row : max)

  return (
    <section className="router-panel dashboard-panel hourly-panel">
      <header className="panel-header">
        <div>
          <h2 className="router-heading">DNS queries by hour</h2>
          <p>Buffered queries from the last 24 hours · Router time</p>
        </div>
        {peak.queries > 0 && (
          <p className="query-peak">Peak <strong>{peak.queries.toLocaleString('en-US')}</strong> at {peak.hour}</p>
        )}
      </header>
      <div className="hourly-plot">
        {peak.queries === 0 ? (
          <p className="dashboard-message">No DNS queries recorded</p>
        ) : (
          <ResponsiveContainer width="100%" height="100%">
            <AreaChart data={data} accessibilityLayer margin={{ top: 8, right: 12, bottom: 0, left: 0 }}>
              <defs>
                <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="var(--router-series)" stopOpacity={0.24} />
                  <stop offset="100%" stopColor="var(--router-series)" stopOpacity={0.02} />
                </linearGradient>
              </defs>
              <CartesianGrid vertical={false} stroke="var(--router-line)" strokeDasharray="4 4" />
              <XAxis {...axis} dataKey="hour" interval="equidistantPreserveStart" minTickGap={20} />
              <YAxis {...axis} width={peak.queries > 9999 ? 64 : 48} allowDecimals={false}
                tickFormatter={(n: number) => n.toLocaleString('en-US')} />
              <Tooltip
                cursor={{ stroke: 'var(--router-muted)', strokeDasharray: '4 4' }}
                contentStyle={{ border: '1px solid var(--router-line)', borderRadius: 'var(--router-radius-control)' }}
                formatter={(value) => [Number(value).toLocaleString('en-US'), 'Queries']}
                isAnimationActive={false}
              />
              <Area type="monotone" dataKey="queries" stroke="var(--router-series)" strokeWidth={2.5}
                fill={`url(#${fillId})`} fillOpacity={1} isAnimationActive={false}
                activeDot={{ r: 5, strokeWidth: 2 }} />
              <ReferenceDot x={peak.hour} y={peak.queries} r={5} fill="var(--router-series)" stroke="var(--router-surface)" strokeWidth={2} />
            </AreaChart>
          </ResponsiveContainer>
        )}
      </div>
    </section>
  )
}

import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { securityGet } from '../../api/client'
import { useSecurity, type Overview } from '../../pages/security/feed'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Button, Segmented, Select, Tag } from 'antd'
import { geoMercator, geoPath, geoCentroid, geoGraticule10 } from 'd3-geo'
import { feature } from 'topojson-client'
import type { Topology, GeometryCollection } from 'topojson-specification'
import countries from 'world-atlas/countries-110m.json'
import { numericToAlpha2 } from 'i18n-iso-countries'
import { getAccessLog, getGeo, getMonitorHealth, getOutbound } from '../../api/client'
import type { AccessEntry } from '../../api/types'
import { usePolling } from '../../hooks/usePolling'
import { useSSE } from '../../hooks/useSSE'
import FirewallVerdict, { ConnectionResult } from './FirewallVerdict'
import './TrafficMap.css'

const atlas = countries as unknown as Topology<{ countries: GeometryCollection }>
const land = feature(atlas, atlas.objects.countries).features
const names = new Intl.DisplayNames(['en'], { type: 'region' })
function name(code: string) {
  if (code === 'XX') return 'Private address'
  if (!/^[A-Z]{2}$/.test(code)) return 'Unknown location'
  return names.of(code) ?? code
}
const locations = land.map((country, i) => ({
  country,
  code: numericToAlpha2(country.id ?? '') || 'area' + i,
  center: geoCentroid(country),
}))
const home = locations.find((c) => c.code === 'KR')!.center
// Small territories omitted by the 110m atlas still need an endpoint.
const smallAreas: Record<string, [number, number]> = {
  SG: [103.82, 1.35],
  HK: [114.17, 22.32],
  MO: [113.55, 22.15],
  BH: [50.55, 26.03],
  MT: [14.38, 35.94],
}
const origin = [500, 250]
const grid = geoGraticule10()
type Arrow = {
  alertId?: string
  risk?: string
  code: string
  incoming: boolean
  time: number
  value: number
}
const demo: Arrow[] = ['JP', 'US', 'CN', 'DE', 'AU', 'VN', 'IN', 'CA', 'JP', 'GB'].map((code, i) => ({
  code,
  incoming: i % 2 === 0,
  time: i,
  value: i % 2 === 0 ? 1 : 1024 * (i + 1),
}))
function amount(v: number) {
  return v >= 1048576
    ? (v / 1048576).toFixed(1) + ' MB'
    : v >= 1024
      ? (v / 1024).toFixed(1) + ' KB'
      : v + ' B'
}

function World({
  arrows,
  selected,
  onSelect,
  zoom,
}: {
  arrows: Arrow[]
  selected: string
  onSelect: (code: string) => void
  zoom: boolean
}) {
  const { places, graticule, points } = useMemo(() => {
    const projection = geoMercator()
      .rotate([-home[0], 0])
      .center([0, home[1]])
      .scale(zoom ? 510 : 159)
      .translate([500, 250])
    const path = geoPath(projection)
    const places = locations.map((p) => ({ ...p, shape: path(p.country)!, xy: projection(p.center)! }))
    const points = new Map(places.map((p) => [p.code, p.xy]))
    for (const [code, coords] of Object.entries(smallAreas)) points.set(code, projection(coords)!)
    return { places, graticule: path(grid)!, points }
  }, [zoom])
  const counts = new Set(arrows.map((d) => d.code))
  return (
    <svg
      viewBox="0 0 1000 500"
      className="tm-world"
      role="img"
      aria-label="Inbound and outbound traffic by country, centered on South Korea"
    >
      <defs>
        <radialGradient id="tm-sea">
          <stop stopColor="var(--router-map-horizon)" />
          <stop offset="1" stopColor="var(--router-map-sea)" />
        </radialGradient>
        <filter id="tm-light" x="-100%" y="-100%" width="300%" height="300%">
          <feGaussianBlur stdDeviation="4" />
        </filter>
      </defs>
      <rect width="1000" height="500" fill="url(#tm-sea)" />
      <path d={graticule} fill="none" stroke="var(--router-map-grid)" strokeWidth=".55" opacity=".72" />
      {places.map((p) => (
        <path
          key={p.code}
          d={p.shape}
          className={p.code.length === 2 ? 'tm-country' : ''}
          fill={selected === p.code
            ? 'var(--router-map-selected)'
            : counts.has(p.code) ? 'var(--router-map-activity)' : 'var(--router-map-land)'}
          stroke="var(--router-map-line)"
          strokeWidth=".65"
          onClick={() => p.code.length === 2 && onSelect(p.code)}
        >
          {p.code.length === 2 && <title>{name(p.code)}</title>}
        </path>
      ))}
      <g pointerEvents="none">
        {arrows.map(({ code, incoming, value, risk, alertId }) => {
          const point = points.get(code)
          if (!point || code === 'KR') return null
          const [x, y] = point
          const [start, end] = incoming ? [point, origin] : [origin, point]
          const dx = end[0] - start[0],
            dy = end[1] - start[1]
          const distance = Math.hypot(dx, dy)
          const bend = Math.max(0.28, 28 / Math.max(1, distance)) + (risk ? 0.18 : 0)
          const cx = (x + 500) / 2 + dy * bend,
            cy = (y + 250) / 2 - dx * bend
          const path = 'M' + start.join(',') + ' Q' + cx + ',' + cy + ' ' + end.join(',')
          const color = risk
            ? ['high', 'critical'].includes(risk)
              ? 'var(--router-map-critical)'
              : 'var(--router-map-warning)'
            : incoming
              ? 'var(--router-map-inbound)'
              : 'var(--router-map-outbound)'
          const angle = (Math.atan2(dy, dx) * 180) / Math.PI
          const midpoint = [(start[0] + 2 * cx + end[0]) / 4, (start[1] + 2 * cy + end[1]) / 4]
          return (
            <g key={code + incoming + (alertId || '')} color={color}>
              <path
                d={path}
                fill="none"
                stroke={color}
                strokeWidth="1.9"
                strokeDasharray={incoming ? undefined : '6 4'}
                opacity=".82"
              />
              <path
                d="M-5,-4 L5,0 L-5,4 L-2,0Z"
                fill={color}
                transform={'translate(' + midpoint.join(' ') + ') rotate(' + angle + ')'}
              />
              <path className="tm-moving" d="M-7,-4 L6,0 L-7,4 L-4,0Z" fill={color}>
                <animateMotion
                  dur={Math.min(3, 1.2 + distance / 260) + 's'}
                  repeatCount="indefinite"
                  rotate="auto"
                  path={path}
                />
              </path>
              <circle cx={x} cy={y} r="8" filter="url(#tm-light)" fill={color} opacity=".75" />
              <circle cx={x} cy={y} r="3.3" fill={color}>
                <title>
                  {name(code)} {incoming ? value.toLocaleString('en-US') + (value === 1 ? ' event' : ' events') : amount(value)}
                </title>
              </circle>
            </g>
          )
        })}
        <circle cx="500" cy="250" r="21" stroke="var(--router-map-hub)" fill="var(--router-map-hub)" fillOpacity=".12" />
        <circle cx="500" cy="250" r="11" fill="var(--router-surface)" />
        <path d="M493 249L500 243L507 249H505V255H501V251H499V255H495V249Z" fill="var(--router-map-horizon)" />
        <rect x="448" y="277" width="104" height="24" rx="6" fill="var(--router-map-sea)" opacity=".94" />
        <text x="500" y="294" fill="var(--router-console-text)" fontSize="14" fontWeight="600" textAnchor="middle">
          South Korea
        </text>
      </g>
    </svg>
  )
}

export default function TrafficMap({ compact = false }: { compact?: boolean }) {
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const { summary, tick, health: journal } = useSecurity()
  const [hours, setHours] = useState(24)
  const [choice, choose] = useState(() => params.get('country') || '')
  const { data: region } = usePolling(
    useCallback(
      () =>
        journal?.available && hours !== 24
          ? securityGet<Overview>('overview', { range: hours === 1 ? '1h' : '7d' })
          : Promise.resolve(null),
      [hours, tick, journal?.available]
    ),
    30000
  )
  const risks = hours === 24 ? summary : region
  const [filter, setFilter] = useState<{ port: number; protocol: string } | null>(null)
  const setChoice = (code: string) => {
    choose(code)
    setFilter(null)
  }
  const [zoom, setZoom] = useState(false)
  const [preview, setPreview] = useState(false)
  const [direction, setDirection] = useState('Both')
  const [now, setNow] = useState(Date.now)
  const lastSample = useRef(0)
  const [flows, setFlows] = useState<Arrow[]>([])
  const { data: health, error: healthError, updated: healthTime } = usePolling(getMonitorHealth, 5000)
  const clockOffset = health?.serverTime ? health.serverTime - healthTime : 0
  const { data: out, error: outError } = usePolling(getOutbound, 2500)
  const {
    data: incoming,
    connected,
    gap,
  } = useSSE<AccessEntry>('/api/sse/access-log', { maxItems: 150 })
  const query = useCallback(() => getGeo(hours), [hours])
  const { data: report, error: reportError } = usePolling(query, 10000)
  const selected = choice || report?.groups[0]?.code || ''
  const to = report?.to
  const detail = useCallback(async () => {
    if (!selected || !to) return null
    const [ports, events] = await Promise.all([
      getGeo(hours, selected, to),
      getAccessLog({
        hours: String(hours),
        country: selected,
        to: String(to),
        limit: '10',
        ...(filter ? { dest_port: String(filter.port), protocol: filter.protocol } : {}),
      }),
    ])
    return { ports: ports.groups, events }
  }, [hours, selected, to, filter])
  const { data: details, error: detailError, loading: detailLoading } = usePolling(detail, 30000)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  useEffect(() => {
    if (!out?.time || lastSample.current === out.time) return
    lastSample.current = out.time
    const next = Object.entries(out.bytes).map(([code, value]) => ({
      code,
      value,
      incoming: false,
      time: Date.now(),
    }))
    setFlows((old) => [...old.filter((a) => a.time > Date.now() - 9000), ...next])
  }, [out])
  const arrows = useMemo(() => {
    if (preview) return demo
    const merged = new Map<string, Arrow>()
    const paths = new Map(summary?.paths?.map((p) => [p.eventId, p]))
    const hits = incoming
      .filter((e) => e.kind === 'wan')
      .map((e) => ({
        code: e.countryCode || '??',
        alertId: paths.get(e.eventId)?.alertId,
        risk: paths.get(e.eventId)?.severity,
        incoming: true,
        time: Date.parse(e.ingestedAt) - clockOffset,
        value: 1,
      }))
    for (const a of [...flows, ...hits]) {
      if (!Number.isFinite(a.time) || a.time < now - 9000) continue
      const key = a.code + a.incoming + (('alertId' in a && a.alertId) || '')
      merged.set(key, { ...a, value: (merged.get(key)?.value ?? 0) + a.value })
    }
    return [...merged.values()].sort((a, b) => b.time - a.time)
  }, [preview, now, incoming, flows, clockOffset, summary])
  const shown: Arrow[] = arrows.filter(
    (a) => direction === 'Both' || a.incoming === (direction === 'Inbound')
  )
  const running = health?.enabled && health.running && connected && !healthError
  const storage = health?.storage
  const warnings = [
    gap ? 'Live events missed · Check saved history' : '',
    healthError
      ? 'Collector status unavailable'
      : health && !health.enabled
        ? 'Monitoring disabled'
        : health && !health.running
          ? 'Waiting for the WAN collector'
          : '',
    health?.deepInspect && !health.inspection ? 'Waiting for deep inspection' : '',
    health?.enabled && health.sshJournal === false ? 'Waiting for SSH authentication logs' : '',
    health && !health.geoBuiltAt ? 'GeoIP database unavailable' : '',
    (storage && !storage.available) || reportError ? 'Storage unavailable' : '',
    storage?.dropped ? 'Unsaved events · ' + storage.dropped : '',
    health?.streamDrops ? 'Missed live events · ' + health.streamDrops : '',
    health?.traceOverruns ? 'Firewall trace buffer overruns · ' + health.traceOverruns : '',
    outError || out?.state === 'unavailable'
      ? 'Outbound measurements unavailable'
      : out?.state === 'partial'
        ? 'Byte counts unavailable for some connections'
        : '',
  ].filter(Boolean)
  return (
    <section className="traffic-map">
      <div className="tm-head">
        <div>
          <div className="tm-eyebrow">Home Router / KR</div>
          <h2>Live traffic</h2>
        </div>
        <div className="tm-tools">
          <Segmented options={['Both', 'Inbound', 'Outbound']} value={direction} onChange={setDirection} />
          <Button onClick={() => setZoom((v) => !v)}>{zoom ? 'World view' : 'Zoom to East Asia'}</Button>
          <Button
            type={preview ? 'primary' : 'default'}
            onClick={() => {
              setPreview((v) => !v)
              setChoice('')
            }}
          >
            {preview ? 'Back to live' : 'Show demo'}
          </Button>
        </div>
      </div>
      {warnings.length > 0 && <Alert type="warning" showIcon message={warnings.join(' · ')} />}
      <div className="tm-stage">
        <div className="tm-top">
          <b className={preview ? 'demo' : running ? 'online' : ''}>
            ● {preview ? 'Demo' : running ? 'LIVE' : 'Connecting'}
          </b>
          <span>
            <em>→</em> Inbound · WAN
          </span>
          <span>
            <em>⇢</em> Outbound · LAN
          </span>
        </div>
        <World
          zoom={zoom}
          selected={preview ? '' : selected}
          arrows={shown.slice(0, 32)}
          onSelect={(code) =>
            compact && !preview
              ? navigate('/security?country=' + encodeURIComponent(code))
              : setChoice(code)
          }
        />
        <div className="tm-feed">
          {shown.length === 0 && <span>No activity in the last 9 seconds.</span>}
          {shown.slice(0, 8).map((a) => (
            <button
              key={a.code + a.incoming + (a.alertId || '')}
              onClick={() =>
                a.alertId
                  ? navigate('/security/alerts/' + a.alertId)
                  : compact && !preview
                    ? navigate('/security?country=' + encodeURIComponent(a.code))
                    : setChoice(a.code)
              }
            >
              <b style={{ color: a.incoming ? 'var(--router-map-inbound)' : 'var(--router-map-outbound)' }}>
                {a.alertId ? '⚠ ' : ''}
                {a.incoming ? name(a.code) + ' → KR' : 'KR → ' + name(a.code)}
              </b>
              {a.incoming ? a.value.toLocaleString('en-US') + (a.value === 1 ? ' event' : ' events') : amount(a.value)}
            </button>
          ))}
        </div>
      </div>
      <div className="tm-note">
        The map shows the last 9 seconds of activity by country. Outbound totals use changes in active
        connections sampled every 3 seconds. Local and unknown locations appear only in the list.
        <a href="https://db-ip.com/" rel="noreferrer" target="_blank">
          IP Geolocation by DB-IP
        </a>
      </div>
      {!preview && (
        <div className="soc-filters">
          {compact && <Link to="/security">Full map →</Link>}
          {risks?.countries?.map((c) => (
            <Link
              className={'soc-level ' + (c.level >= 3 ? 'critical' : 'medium')}
              key={c.country}
              to={
                '/security/alerts?status=open&country=' +
                encodeURIComponent(c.country) +
                '&since=' +
                (risks.asOf - hours * 3600000)
              }
            >
              {name(c.country)} · Alerts {c.total}
            </Link>
          ))}
        </div>
      )}
      {!preview && !compact && (
        <>
          <div className="tm-head">
            <h3>
              WAN observations ·{' '}
              {report ? report.groups.reduce((n, g) => n + g.count, 0).toLocaleString('en-GB') : '—'}
            </h3>
            <div className="tm-tools">
              <Segmented
                options={[
                  { label: '1 hour', value: 1 },
                  { label: '24 hours', value: 24 },
                  { label: '7 days', value: 168 },
                ]}
                value={hours}
                onChange={(v) => {
                  setHours(v)
                  setChoice('')
                }}
              />
              <Select
                style={{ minWidth: 175 }}
                placeholder="Select a country"
                value={selected || undefined}
                onChange={setChoice}
                options={report?.groups.map((g) => ({
                  label: name(g.code) + ' · ' + g.count,
                  value: g.code,
                }))}
              />
            </div>
          </div>
          <div className="tm-note">
            {storage?.available === false
              ? 'Storage status unavailable'
              : storage?.first
                ? 'Earliest saved observation ' + new Date(storage.first).toLocaleString('en-GB')
                : 'No saved observations'}
            {health?.geoBuiltAt ? ' · GeoIP ' + new Date(health.geoBuiltAt).toLocaleDateString('en-GB') : ''}
            {to && ' · As of ' + new Date(to).toLocaleTimeString('en-GB')}
            {storage?.first && report && storage.first > report.from ? ' · Partial coverage' : ''}
            <div>
              {health?.enabled && health.running && health.verdictTracing === false
                ? 'Firewall verdicts are currently unavailable.'
                : 'Allowed means the firewall let the traffic through.'}
              {' '}A TCP connection alone does not confirm a login. A matching router log entry confirms SSH authentication.
              Brief connections and gaps in monitoring can leave the result unconfirmed.
            </div>
          </div>
          {detailError && <Alert type="error" message="Could not load observation details" />}
          {selected && (
            <div className="tm-details">
              <strong>{name(selected)}</strong>
              <span>Unique IPs {report?.groups.find((g) => g.code === selected)?.unique ?? 0}</span>
              {details?.ports.slice(0, 8).map((p) => (
                <Tag.CheckableTag
                  key={p.protocol + p.port}
                  checked={p.port === filter?.port && p.protocol === filter?.protocol}
                  onChange={(checked) => setFilter(checked && p.port ? p : null)}
                >
                  {p.protocol.toUpperCase()} {p.port || '—'} · {p.count}
                </Tag.CheckableTag>
              ))}
              {!detailLoading && !details?.events.length && !detailError && (
                <span>No observations in this period.</span>
              )}
            </div>
          )}
          {details?.events.map((e) => (
            <div className="tm-event" key={e.eventId}>
              <time>{new Date(e.timestamp).toLocaleString('en-GB')}</time>
              <span>{e.sourceIp}{e.sourcePort > 0 && `:${e.sourcePort}`}</span>
              <span>
                {e.service ? e.service + ' · ' : ''}
                {e.protocol.toUpperCase()} / {e.destPort || '—'}
              </span>
              <FirewallVerdict entry={e} />
              <ConnectionResult entry={e} />
            </div>
          ))}
        </>
      )}
    </section>
  )
}

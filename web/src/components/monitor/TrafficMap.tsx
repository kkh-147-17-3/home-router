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
import FirewallVerdict from './FirewallVerdict'
import './TrafficMap.css'

const atlas = countries as unknown as Topology<{ countries: GeometryCollection }>
const land = feature(atlas, atlas.objects.countries).features
const names = new Intl.DisplayNames(['ko'], { type: 'region' })
function name(code: string) {
  if (code === 'XX') return '사설 주소'
  if (!/^[A-Z]{2}$/.test(code)) return '위치 미확인'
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
      aria-label="대한민국을 중심으로 한 국가별 수신 및 송신 흐름"
    >
      <defs>
        <radialGradient id="tm-sea">
          <stop stopColor="#103553" />
          <stop offset="1" stopColor="#071827" />
        </radialGradient>
        <filter id="tm-light" x="-100%" y="-100%" width="300%" height="300%">
          <feGaussianBlur stdDeviation="4" />
        </filter>
      </defs>
      <rect width="1000" height="500" fill="url(#tm-sea)" />
      <path d={graticule} fill="none" stroke="#24445e" strokeWidth=".55" opacity=".72" />
      {places.map((p) => (
        <path
          key={p.code}
          d={p.shape}
          className={p.code.length === 2 ? 'tm-country' : ''}
          fill={selected === p.code ? '#477d9d' : counts.has(p.code) ? '#285777' : '#193950'}
          stroke="#426079"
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
              ? '#ff665c'
              : '#ffe568'
            : incoming
              ? '#39ead8'
              : '#ffbd59'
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
                  {name(code)} {incoming ? value + '건' : amount(value)}
                </title>
              </circle>
            </g>
          )
        })}
        <circle cx="500" cy="250" r="21" stroke="#a0e3ff" fill="#39bfff" fillOpacity=".12" />
        <circle cx="500" cy="250" r="11" fill="#f2fbff" />
        <path d="M493 249L500 243L507 249H505V255H501V251H499V255H495V249Z" fill="#094365" />
        <rect x="458" y="277" width="84" height="24" rx="6" fill="#061827" opacity=".94" />
        <text x="500" y="294" fill="#e3f7ff" fontSize="14" fontWeight="600" textAnchor="middle">
          대한민국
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
  const [direction, setDirection] = useState('양방향')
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
    (a) => direction === '양방향' || a.incoming === (direction === '수신')
  )
  const running = health?.enabled && health.running && connected && !healthError
  const storage = health?.storage
  const warnings = [
    gap ? '실시간 기록 일부 누락 · 저장 이력 확인' : '',
    healthError
      ? '수집 상태 확인 실패'
      : health && !health.enabled
        ? '모니터링 비활성'
        : health && !health.running
          ? 'WAN 수집기 대기 중'
          : '',
    health?.deepInspect && !health.inspection ? '심층 검사 대기 중' : '',
    health && !health.geoBuiltAt ? 'GeoIP DB 사용 불가' : '',
    (storage && !storage.available) || reportError ? '저장소 사용 불가' : '',
    storage?.dropped ? '저장 누락 ' + storage.dropped + '건' : '',
    health?.streamDrops ? '스트림 누락 ' + health.streamDrops + '건' : '',
    health?.traceOverruns ? '방화벽 추적 버퍼 초과 ' + health.traceOverruns + '회' : '',
    outError || out?.state === 'unavailable'
      ? '송신량 수집 실패'
      : out?.state === 'partial'
        ? '일부 연결의 바이트 측정 불가'
        : '',
  ].filter(Boolean)
  return (
    <section className="traffic-map">
      <div className="tm-head">
        <div>
          <div className="tm-eyebrow">HOME ROUTER / KR</div>
          <h2>실시간 트래픽</h2>
        </div>
        <div className="tm-tools">
          <Segmented options={['양방향', '수신', '송신']} value={direction} onChange={setDirection} />
          <Button onClick={() => setZoom((v) => !v)}>{zoom ? '세계 전체' : '동아시아 확대'}</Button>
          <Button
            type={preview ? 'primary' : 'default'}
            onClick={() => {
              setPreview((v) => !v)
              setChoice('')
            }}
          >
            {preview ? '실시간 복귀' : '예시 재생'}
          </Button>
        </div>
      </div>
      {warnings.length > 0 && <Alert type="warning" showIcon message={warnings.join(' · ')} />}
      <div className="tm-stage">
        <div className="tm-top">
          <b className={preview ? 'demo' : running ? 'online' : ''}>
            ● {preview ? '가상 데이터' : running ? 'LIVE' : '연결 대기'}
          </b>
          <span>
            <em>→</em> 수신 · WAN 관측
          </span>
          <span>
            <em>⇢</em> 송신 · LAN 발신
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
          {shown.length === 0 && <span>최근 9초간 표시할 활동이 없습니다.</span>}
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
              <b style={{ color: a.incoming ? '#39ead8' : '#ffbd59' }}>
                {a.alertId ? '⚠ ' : ''}
                {a.incoming ? name(a.code) + ' → KR' : 'KR → ' + name(a.code)}
              </b>
              {a.incoming ? a.value + '건' : amount(a.value)}
            </button>
          ))}
        </div>
      </div>
      <div className="tm-note">
        국가 대표점 기준 · 최근 9초 · 송신량은 3초 간격 활성 연결 증분 · 국내 및 위치 미확인은 목록에만
        표시
        <a href="https://db-ip.com/" rel="noreferrer" target="_blank">
          IP Geolocation by DB-IP
        </a>
      </div>
      {!preview && (
        <div className="soc-filters">
          {compact && <Link to="/security">전체 지도 →</Link>}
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
              {name(c.country)} · 경보 {c.total}
            </Link>
          ))}
        </div>
      )}
      {!preview && !compact && (
        <>
          <div className="tm-head">
            <h3>
              WAN 관측 이력 ·{' '}
              {report ? report.groups.reduce((n, g) => n + g.count, 0).toLocaleString() + '건' : '—'}
            </h3>
            <div className="tm-tools">
              <Segmented
                options={[
                  { label: '1시간', value: 1 },
                  { label: '24시간', value: 24 },
                  { label: '7일', value: 168 },
                ]}
                value={hours}
                onChange={(v) => {
                  setHours(v)
                  setChoice('')
                }}
              />
              <Select
                style={{ minWidth: 175 }}
                placeholder="국가 선택"
                value={selected || undefined}
                onChange={setChoice}
                options={report?.groups.map((g) => ({
                  label: name(g.code) + ' · ' + g.count + '건',
                  value: g.code,
                }))}
              />
            </div>
          </div>
          <div className="tm-note">
            {storage?.available === false
              ? '보관 상태 확인 불가'
              : storage?.first
                ? '보관 중인 첫 관측 ' + new Date(storage.first).toLocaleString()
                : '보관 기록 없음'}
            {health?.geoBuiltAt ? ' · GeoIP ' + new Date(health.geoBuiltAt).toLocaleDateString() : ''}
            {to && ' · 조회 기준 ' + new Date(to).toLocaleTimeString()}
            {storage?.first && report && storage.first > report.from ? ' · 일부 기간만 기록됨' : ''}
            <div>
              {health?.enabled && health.running && health.verdictTracing === false
                ? '현재 방화벽 판정을 수집할 수 없어 새 기록은 미확인으로 표시됩니다.'
                : '허용은 방화벽을 통과했다는 뜻입니다. 서비스 접속 성공 여부는 별도로 확인해야 합니다.'}
            </div>
          </div>
          {detailError && <Alert type="error" message="상세 기록을 불러오지 못했습니다" />}
          {selected && (
            <div className="tm-details">
              <strong>{name(selected)}</strong>
              <span>고유 IP {report?.groups.find((g) => g.code === selected)?.unique ?? 0}개</span>
              {details?.ports.slice(0, 8).map((p) => (
                <Tag.CheckableTag
                  key={p.protocol + p.port}
                  checked={p.port === filter?.port && p.protocol === filter?.protocol}
                  onChange={(checked) => setFilter(checked && p.port ? p : null)}
                >
                  {p.protocol.toUpperCase()} {p.port || '—'} · {p.count}건
                </Tag.CheckableTag>
              ))}
              {!detailLoading && !details?.events.length && !detailError && (
                <span>해당 기간에 관측 기록이 없습니다.</span>
              )}
            </div>
          )}
          {details?.events.map((e) => (
            <div className="tm-event" key={e.eventId}>
              <time>{new Date(e.timestamp).toLocaleString()}</time>
              <span>{e.sourceIp}</span>
              <span>
                {e.service ? e.service + ' · ' : ''}
                {e.protocol.toUpperCase()} / {e.destPort || '—'}
              </span>
              <FirewallVerdict entry={e} korean />
            </div>
          ))}
        </>
      )}
    </section>
  )
}

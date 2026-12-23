import { useCallback, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Drawer, Input, Pagination, Select } from 'antd'
import { SearchOutlined } from '@ant-design/icons'
import { getIncidentContext } from '../../api/client'
import type { HealthIncident, IncidentContext } from '../../api/health'
import {
  Badge,
  date,
  precise,
  duration,
  incidentDuration,
  Panel,
  Summary,
  usePanelPolling,
  type Feed,
} from './Common'
import { History } from './Charts'

const areas: Record<string, string> = {
  wan: 'WAN',
  lan: 'LAN',
  internet: 'Internet',
  gateway: 'Gateway',
  quality: 'Quality',
  network: 'Network',
  dns: 'DNS',
  dhcp: 'DHCP',
  nat: 'NAT',
  system: 'System',
  hardware: 'Hardware',
  runtime: 'Runtime',
  collector: 'Monitoring',
  service: 'Services',
}
function area(i: HealthIncident) {
  return areas[i.key.split('.')[0]] || 'Other'
}

function guidance(key: string, evidence?: IncidentContext['evidence']) {
  const state = (name: string) => evidence?.find((c) => c.key === name)?.status
  if (key === 'internet' || key.startsWith('dns.') || key === 'gateway') {
    if (state('wan.link') === 'failed')
      return 'The WAN carrier was down when this check failed. Start with the router port, cable and modem or ONT.'
    if (state('wan.link') === 'ok' && state('wan.route') === 'failed')
      return 'Carrier was up but the default route was missing. Check the WAN lease and routing configuration.'
    if (state('wan.link') === 'ok' && state('internet') === 'failed') {
      if (state('gateway') === 'ok')
        return 'The gateway responded while all external checks failed. Check the provider path beyond the gateway and any upstream filtering.'
      if (state('gateway') === 'failed')
        return 'The gateway and external targets both failed. Check the gateway, WAN lease and provider handoff. Gateway ICMP filtering can affect this result.'
    }
    if (key.startsWith('dns.') && state('internet') === 'ok')
      return 'External IPs responded. Compare the local DNS listener with each upstream resolver to isolate the DNS failure.'
  }
  if (key === 'wan.link')
    return 'Check the WAN cable and the modem or ONT port log at these timestamps. A carrier change alone cannot identify which endpoint initiated it.'
  if (key === 'lan.link')
    return 'Check the LAN adapter, USB connections and switch or access point. External probes can still succeed during a LAN outage.'
  if (key.startsWith('wan.'))
    return 'Compare the WAN lease, default route and carrier changes before checking the modem.'
  if (key.startsWith('quality.'))
    return 'Compare latency with WAN throughput and CPU. A simultaneous rise can suggest queuing. ICMP filtering can also change the loss rate.'
  if (key.startsWith('service.'))
    return 'Check the local service, forwarding rules and published DNS record. Verifying the public route requires an outside observer.'
  if (key.startsWith('dns.'))
    return 'Compare the local DNS listener and upstream responses with external IP reachability. Check whether responses were served from cache.'
  if (key.startsWith('dhcp.'))
    return 'Inspect free addresses, declined offers and lease writes. A sent reply does not prove delivery to the client.'
  if (key.startsWith('hardware.'))
    return 'Match the device and bus to the WAN or LAN interface. Corrected errors alone do not prove a service interruption.'
  if (key.startsWith('collector.'))
    return 'Check the data source before interpreting gaps as outages. Missing measurements are excluded from the external success rate.'
  if (key.startsWith('system.') || key.startsWith('runtime.'))
    return 'Compare CPU, SoftIRQ and memory with traffic. Look for resource pressure at the time of the event.'
  if (key.startsWith('nat.'))
    return 'Inspect IP forwarding, router-owned NAT chains and conntrack capacity. Router-originated checks do not test LAN forwarding.'
  return 'Compare the physical links, default route and other targets at the same time. A single failed endpoint does not establish an Internet outage.'
}

function Detail({ incident: i, feed }: { incident: HealthIncident; feed: Feed }) {
  const now = feed.data!.now
  const load = useCallback(() => getIncidentContext(i.id), [i.id, i.status])
  const context = usePanelPolling(load, i.status === 'recovered' && now - i.last < 300000 ? 15000 : 300000)
  const evidence = context.data?.evidence
  const incoming = context.data?.wan
  const end = i.status === 'open' ? now : i.last
  const related = feed.incidents.data
    ?.filter(
      (x) => x.id !== i.id && x.start <= end + 60000 && (x.status === 'open' || x.last >= i.start - 60000)
    )
    .slice(0, 8)
  return (
    <div className="router-page hl hl-detail">
      <div className="hl-row">
        <div>
          <span className="hl-note">
            {area(i)} · {new Date(i.start).toLocaleDateString('en-GB')} ·{' '}
            {Intl.DateTimeFormat().resolvedOptions().timeZone}
          </span>
          <h2 className="router-heading">{i.label}</h2>
        </div>
        <div className="hl-controls">
          <Badge state={i.severity} />
          <Badge state={i.status} />
        </div>
      </div>
      <Summary
        items={[
          ['First seen', precise(i.start)],
          ['Occurrences', i.count],
          ['Affected time', incidentDuration(i, now)],
          ['Elapsed', i.status === 'interrupted' ? '—' : duration(end - i.start)],
        ]}
      />
      <div className="hl-message">
        {i.key === 'wan.link' && (
          <strong>
            {i.count > 1 ? 'Repeated WAN link loss' : 'WAN link loss'} · Devices using this uplink
            <br />
          </strong>
        )}
        {i.key === 'lan.link' && (
          <strong>
            LAN link loss · Devices behind this adapter
            <br />
          </strong>
        )}
        {guidance(i.key, evidence)}
      </div>
      <Panel title="Timeline" extra={<Link to={'/logs?at=' + i.start}>Service logs ±3 min →</Link>}>
        {i.imported && <p className="hl-note">Reconstructed from paired kernel messages during this boot.</p>}
        {i.status === 'interrupted' && (
          <p className="hl-note">Observation stopped. The recovery time is unknown.</p>
        )}
        {i.truncated && (
          <p className="hl-note">Frequent events are grouped. Only selected transitions are shown.</p>
        )}
        {incoming && incoming.before > 0 && (
          <p className="hl-note">{precise(incoming.before)} · Last inbound WAN observation before onset</p>
        )}
        <ol className="hl-timeline">
          {i.timeline.map((t, n) => (
            <li key={n}>
              <time>{precise(t.at)}</time>
              <Badge state={t.state} />
              <span>{t.detail}</span>
            </li>
          ))}
        </ol>
        {incoming && incoming.after > 0 && (
          <p className="hl-note">{precise(incoming.after)} · First inbound WAN observation after recovery</p>
        )}
        {incoming && (
          <small>
            Inbound records within five minutes of each boundary. A quiet log alone cannot establish an
            outage.
          </small>
        )}
      </Panel>
      {context.error && (
        <p className="hl-alert" role="alert">
          Additional observations unavailable
        </p>
      )}
      {!!evidence?.length && (
        <Panel
          title="Path at first detection"
          note="Most recent observations at that point. Individual checks run at different intervals."
        >
          <div className="hl-grid">
            {evidence.map((c) => (
              <div key={c.key} className="hl-check">
                <div>
                  {c.label}
                  <small>{date(c.at)}</small>
                </div>
                <Badge state={c.status} />
              </div>
            ))}
          </div>
        </Panel>
      )}
      {!!related?.length && (
        <Panel title="Other events within one minute">
          {related.map((v) => (
            <Link className="hl-recent" key={v.id} to={'?id=' + v.id}>
              <span>
                {v.label}
                <small>{date(v.start)}</small>
              </span>
              <Badge state={v.status} />
            </Link>
          ))}
        </Panel>
      )}
      <History key={i.id} view="incident" incident={i} now={now} />
    </div>
  )
}

export function Incidents({ feed }: { feed: Feed }) {
  const [query, setQuery] = useState('')
  const [state, setState] = useState('all')
  const [scope, setScope] = useState('All areas')
  const [level, setLevel] = useState('all')
  const [page, setPage] = useState(1)
  const [params, setParams] = useSearchParams()
  const id = params.get('id')
  const all = feed.incidents.data || []
  const detail = all.find((i) => i.id === id)
  const rows = all.filter(
    (i) =>
      (state === 'all' || i.status === state) &&
      (scope === 'All areas' || area(i) === scope) &&
      (level === 'all' || i.severity === level) &&
      [i.key, i.label, area(i), date(i.start), ...i.timeline.map((e) => e.detail)]
        .join(' ')
        .toLowerCase()
        .includes(query.trim().toLowerCase())
  )
  const shown = Math.min(page, Math.max(1, Math.ceil(rows.length / 15)))
  const options = (keys: string[]) =>
    keys.map((s) => ({ value: s, label: s.charAt(0).toUpperCase() + s.slice(1) }))
  return (
    <Panel
      title="Incident history"
      note={`Most recent 512 records · up to ${feed.data!.days} days · times in ${Intl.DateTimeFormat().resolvedOptions().timeZone}`}
    >
      <div className="hl-filters">
        <Input
          prefix={<SearchOutlined />}
          placeholder="Search events or time"
          aria-label="Search incidents"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(1)
          }}
          allowClear
        />
        <Select
          aria-label="Area"
          value={scope}
          options={options(['All areas', ...new Set(all.map(area))])}
          onChange={(v) => {
            setScope(v)
            setPage(1)
          }}
        />
        <Select
          aria-label="Severity"
          value={level}
          options={[{ label: 'All levels', value: 'all' }, ...options(['critical', 'warning', 'info'])]}
          onChange={(v) => {
            setLevel(v)
            setPage(1)
          }}
        />
        <Select
          aria-label="Status"
          value={state}
          options={[
            { label: 'All states', value: 'all' },
            ...options(['open', 'recovered', 'event']),
            { label: 'Unverified', value: 'interrupted' },
          ]}
          onChange={(v) => {
            setState(v)
            setPage(1)
          }}
        />
      </div>
      <div className="hl-scroll">
        <table className="hl-table hl-incidents">
          <thead>
            <tr>
              <th>First seen</th>
              <th>Incident</th>
              <th>Severity</th>
              <th>Count</th>
              <th>Affected time</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {rows.slice(15 * (shown - 1), 15 * shown).map((i) => (
              <tr key={i.id} onClick={() => setParams({ id: i.id })}>
                <td>{date(i.start)}</td>
                <td>
                  <Link to={'?id=' + i.id} onClick={(e) => e.stopPropagation()}>
                    {i.label}
                  </Link>
                  <small>
                    {area(i)} · {i.timeline[0]?.detail}
                  </small>
                </td>
                <td>
                  <Badge state={i.severity} />
                </td>
                <td>{i.count}</td>
                <td>{incidentDuration(i, feed.data!.now)}</td>
                <td>
                  <Badge state={i.status} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!rows.length && !feed.incidents.error && (
        <p className="hl-empty">
          {feed.incidents.loading
            ? 'Loading…'
            : all.length
              ? 'No matching records.'
              : 'No incidents recorded yet.'}
        </p>
      )}
      <Pagination
        size="small"
        current={shown}
        total={rows.length}
        pageSize={15}
        showSizeChanger={false}
        onChange={setPage}
        hideOnSinglePage
      />
      <Drawer
        title="Incident details"
        open={!!id}
        onClose={() => setParams({}, { replace: true })}
        width="min(900px, 100vw)"
        destroyOnHidden
      >
        {detail ? (
          <Detail key={detail.id} feed={feed} incident={detail} />
        ) : feed.incidents.loading ? (
          'Loading…'
        ) : (
          'Incident unavailable or no longer retained.'
        )}
      </Drawer>
    </Panel>
  )
}

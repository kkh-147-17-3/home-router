import { Link, useLocation } from 'react-router-dom'
import { getWANInfo, getLANInfo } from '../api/client'
import type { HealthData, InterfaceStats } from '../api/health'
import { usePanelPolling } from './health/Common'
import {
  Badge,
  Checks,
  date,
  Details,
  HealthPage,
  Panel,
  percent,
  qty,
  Recent,
  Summary,
  useHealthFeed,
  type Feed,
} from './health/Common'
import { History, useHistory } from './health/Charts'
import { Incidents } from './health/Incidents'

const tabs = [
  ['', 'Overview'],
  ['quality', 'Internet Quality'],
  ['interfaces', 'Interfaces'],
  ['diagnostics', 'Diagnostics'],
  ['incidents', 'Incidents'],
]

function LinkState({ card }: { card?: InterfaceStats }) {
  return (
    <Badge state={card?.link}>
      {card?.link === 'ok' ? 'Connected' : card?.link === 'failed' ? 'Disconnected' : 'Unknown'}
    </Badge>
  )
}

function Addresses({ data }: { data: HealthData | null }) {
  const wan = usePanelPolling(getWANInfo)
  const lan = usePanelPolling(getLANInfo)
  return (
    <div className="hl-grid">
      <Panel title="WAN" extra={data && <LinkState card={data.interfaces.wan} />}>
        {wan.error && <p className="hl-alert">WAN information unavailable</p>}
        <Details
          items={[
            ['IP', wan.data?.ip],
            ['Interface', wan.data?.interface],
            ['MAC', wan.data?.mac],
            ...(data
              ? ([
                  ['Gateway', data.services.gateway],
                  ['Lease expiry', date(data.services.leaseExpiry)],
                ] as [string, string][])
              : []),
          ]}
        />
      </Panel>
      <Panel title="LAN" extra={data && <LinkState card={data.interfaces.lan} />}>
        {lan.error && <p className="hl-alert">LAN information unavailable</p>}
        <Details
          items={[
            ['Subnet', lan.data?.subnet],
            ['Gateway', lan.data?.gateway],
            ['Interface', lan.data?.interface],
            ['MAC', lan.data?.mac],
            ...(data
              ? ([['Addresses free', data.services.poolFree + ' / ' + data.services.poolSize]] as [
                  string,
                  string,
                ][])
              : []),
          ]}
        />
      </Panel>
    </div>
  )
}

function Overview({ feed }: { feed: Feed }) {
  const d = feed.data!
  const availability = useHistory(86400000, null)
  const a = availability.data
  const internet = d.checks.internet
  const primary = d.probes['internet.' + d.primary]
  const issues = Object.values(d.checks)
    .filter((c) => c.status === 'failed')
    .sort((a, b) => a.severity.localeCompare(b.severity))
  return (
    <>
      <Summary
        items={[
          [
            'Internet',
            <Badge state={internet?.status}>
              {!d.activeProbes
                ? 'Not probed'
                : internet?.status === 'ok'
                  ? 'Reachable'
                  : internet?.status === 'failed'
                    ? 'Unreachable'
                    : undefined}
            </Badge>,
            internet?.detail || 'External probes disabled',
          ],
          [
            '24h check success',
            a && a.attempts ? qty((100 * a.successes) / a.attempts, '%', 3) : '—',
            availability.error ? 'History unavailable' : qty(a?.attempts) + ' measured rounds',
          ],
          ['Round trip', qty(primary?.rtt, ' ms'), primary?.target || 'No ICMP sample'],
          ['Open incidents', <Link to="/network/incidents">{d.open}</Link>, 'Across all monitored areas'],
        ]}
      />
      {!!issues.length && (
        <Link className="hl-alert hl-row" to="/network/incidents">
          <strong>
            {issues
              .slice(0, 3)
              .map((c) => c.label)
              .join(' · ')}
          </strong>
          Review incidents →
        </Link>
      )}
      <Addresses data={d} />
      {d.activeProbes && <History view="overview" now={d.now} />}
      <Recent feed={feed} />
    </>
  )
}

function Quality({ data: d }: { data: HealthData }) {
  const p = d.probes['internet.' + d.primary]
  return (
    <>
      <Summary
        items={[
          ['Round trip', qty(p?.rtt, ' ms'), p?.target || 'Primary target'],
          ['P95', qty(p?.p95, ' ms'), 'Recent ICMP replies'],
          ['Jitter', qty(p?.jitter, ' ms'), 'Mean sequential change'],
          ['ICMP loss', qty(p?.loss, '%'), qty(p?.samples) + ' recent attempts'],
        ]}
      />
      {d.activeProbes && (
        <Panel
          title="Probe results"
          note="Up to 60 attempts per target. TCP fallback confirms reachability and is excluded from ICMP timings."
        >
          <div className="hl-scroll">
            <table className="hl-table">
              <thead>
                <tr>
                  <th>Target</th>
                  <th>Method</th>
                  <th>Latest</th>
                  <th>Avg</th>
                  <th>Max</th>
                  <th>P95</th>
                  <th>P99</th>
                  <th>Jitter</th>
                  <th>Loss</th>
                </tr>
              </thead>
              <tbody>
                {Object.entries(d.probes).map(([key, v]) => (
                  <tr key={key}>
                    <td>
                      <strong>{d.checks[key]?.label}</strong>
                      {v.target !== d.checks[key]?.label && <small>{v.target}</small>}
                    </td>
                    <td>
                      {v.method}
                      <small>{v.samples} samples</small>
                      {key.startsWith('dns.') && <small>{qty(v.timeouts)} timeouts</small>}
                    </td>
                    {[v.rtt, v.average, v.maximum, v.p95, v.p99, v.jitter].map((x, i) => (
                      <td key={i}>{qty(x, ' ms')}</td>
                    ))}
                    <td>
                      {qty(v.loss, '%')}
                      {key.startsWith('dns.') && v.loss >= 0 && <small>{qty(100 - v.loss, '%')} valid</small>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      <Checks title="Quality checks" data={d} prefixes={['quality']} />
      <History view="network" now={d.now} />
    </>
  )
}

function Interfaces({ data: d }: { data: HealthData }) {
  return (
    <div className="hl-grid">
      {['wan', 'lan'].map((role) => {
        const n = d.interfaces[role]
        if (!n) return null
        const negotiation = d.checks[role + '.negotiation']
        return (
          <Panel title={role.toUpperCase() + ' · ' + n.name} key={role} extra={<LinkState card={n} />}>
            <Details
              items={[
                ['Link speed', qty(n.speed, ' Mb/s') + ' · ' + (n.duplex || '—')],
                ['Driver', n.driver],
                ['Device path', n.bus],
                ['Power', n.power],
                ['Carrier changes', qty(n.changes)],
                ['Receive / transmit', qty(n.rx, ' Mb/s') + ' / ' + qty(n.tx, ' Mb/s')],
              ]}
            />
            {negotiation && (
              <p className="hl-note">
                {date(negotiation.at)} · {negotiation.detail}
              </p>
            )}
            <div className="hl-scroll">
              <table className="hl-table hl-counts">
                <thead>
                  <tr>
                    <th>Counter</th>
                    <th>Total</th>
                    <th>Last interval</th>
                  </tr>
                </thead>
                <tbody>
                  {Object.entries(n.counters || {}).map(([k, v]) => (
                    <tr key={k}>
                      <td>{k}</td>
                      <td>{qty(v)}</td>
                      <td
                        className={n.delta?.[k] > 0 && /errors|dropped|collisions/.test(k) ? 'hl-rise' : ''}
                      >
                        {qty(n.delta?.[k])}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {!Object.keys(n.counters || {}).length && (
              <p className="hl-note">Interface counters unavailable</p>
            )}
          </Panel>
        )
      })}
    </div>
  )
}

function Diagnostics({ data: d }: { data: HealthData }) {
  const s = d.services
  return (
    <>
      <div className="hl-grid">
        <Checks title="Internet path" prefixes={['wan', 'lan', 'gateway', 'internet']} data={d} />
        <Checks title="Router & services" prefixes={['nat', 'dhcp', 'service']} data={d} />
        <Checks title="DNS checks" prefixes={['dns']} data={d} extra={<Link to="/dns">DNS log →</Link>} />
        <Checks
          title="Data collection"
          prefixes={['collector']}
          data={d}
          extra={<Link to="/logs">Logs →</Link>}
        />
        <Panel title="Forwarding & leases" extra={<Link to="/dhcp">DHCP →</Link>}>
          <Details
            items={[
              ['Conntrack', qty(s.connections) + ' / ' + qty(s.limit)],
              ['Utilization', qty(percent(s.connections, s.limit), '%')],
              ['New LAN flows', qty(s.flowRate, ' /s')],
              ['Insert failures · last interval', qty(s.insertFailed)],
              ['Drops / early evictions', qty(s.ctDrops) + ' / ' + qty(s.earlyDrops)],
              ['Dynamic addresses free', s.poolFree + ' / ' + s.poolSize],
              ['DHCP replies · 1m', qty(s.dhcpReplies)],
              ['DHCP requests unassigned · 1m', qty(s.dhcpUnassigned)],
              ['Slowest reply · 1m', s.dhcpReplies ? qty(s.dhcpMax, ' ms') : '—'],
              ['Trace overruns', qty(s.traceOverruns)],
            ]}
          />
        </Panel>
        <Panel title="DNS activity" note="Last minute · excluding blocked queries and local root SOA checks">
          <Details
            items={[
              ['Requests', qty(s.dnsRequests)],
              ['Failures / stale', s.dnsFailed + ' / ' + s.dnsStale],
              ['P95 / P99', qty(s.dnsP95, ' ms') + ' / ' + qty(s.dnsP99, ' ms')],
              ['Overlapping misses', qty(s.dnsOverlap)],
              ['Cache hits', qty(percent(s.dnsHits, s.dnsRequests), '%')],
              ['Cache entries', s.cacheLimit ? s.cacheSize + ' / ' + s.cacheLimit : '—'],
              ['Evicted since startup', qty(s.evictions)],
            ]}
          />
        </Panel>
      </div>
      {!!s.flows?.length && (
        <Panel
          title="LAN connections"
          note="Up to 32 clients by connection count. Brief connections between three-second snapshots can be missed."
        >
          <div className="hl-scroll">
            <table className="hl-table hl-counts">
              <thead>
                <tr>
                  <th>Client IP</th>
                  <th>Tracked</th>
                  <th>New / s</th>
                </tr>
              </thead>
              <tbody>
                {s.flows.map((c) => (
                  <tr key={c.ip}>
                    <td>{c.ip}</td>
                    <td>{qty(c.count)}</td>
                    <td>{qty(c.rate)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  )
}

export default function NetworkPage() {
  const feed = useHealthFeed()
  const page = useLocation().pathname.split('/')[2] || ''
  const d = feed.data
  return (
    <HealthPage title="Network" tabs={tabs} feed={feed}>
      {d && !d.activeProbes && (
        <p className="hl-message">Passive monitoring only. External and DNS probes are disabled.</p>
      )}
      {!d ? (
        <Addresses data={null} />
      ) : page === 'quality' ? (
        <Quality data={d} />
      ) : page === 'interfaces' ? (
        <Interfaces data={d} />
      ) : page === 'diagnostics' ? (
        <Diagnostics data={d} />
      ) : page === 'incidents' ? (
        <Incidents feed={feed} />
      ) : (
        <Overview feed={feed} />
      )}
    </HealthPage>
  )
}

import { Link, useLocation } from 'react-router-dom'
import { getUptime, getSystemConfig } from '../api/client'
import type { HealthData } from '../api/health'
import { usePanelPolling } from './health/Common'
import {
  Badge,
  bytes,
  Checks,
  date,
  Details,
  duration,
  HealthPage,
  Panel,
  percent,
  qty,
  Recent,
  Summary,
  useHealthFeed,
} from './health/Common'
import { History } from './health/Charts'

const tabs = [
  ['', 'Overview'],
  ['resources', 'Resources'],
  ['hardware', 'Hardware'],
  ['runtime', 'Runtime'],
  ['configuration', 'Configuration'],
]
const scope = /^(hardware|runtime|system|collector)\./

function Config() {
  const config = usePanelPolling(getSystemConfig, 60000)
  return (
    <Panel title="Configuration" extra={<Badge state="info">Read-only</Badge>}>
      {config.error && (
        <p className="hl-alert" role="alert">
          Configuration unavailable
        </p>
      )}
      {config.loading && <p role="status">Loading configuration…</p>}
      {config.data && <pre className="hl-config">{config.data.config}</pre>}
    </Panel>
  )
}

function Utilization({ data }: { data: HealthData }) {
  const h = data.host
  return (
    <Summary
      items={[
        ['CPU', qty(h.cpu, '%'), (h.cores || []).length + ' logical cores'],
        ['Memory', qty(percent(h.memory - h.available, h.memory), '%'), bytes(h.available) + ' available'],
        ['Disk usage', qty(percent(h.disk - h.diskFree, h.disk), '%'), bytes(h.diskFree) + ' free'],
        ['Temperature', qty(h.temperature, ' °C'), 'Highest reported sensor'],
      ]}
    />
  )
}

function Resources({ data: d }: { data: HealthData }) {
  const h = d.host
  return (
    <>
      <Utilization data={d} />
      <div className="hl-grid">
        <Panel title="CPU utilization" extra={<span className="hl-note">Per core</span>}>
          {(h.cores || []).map((v, i) => (
            <div className="hl-core" key={i}>
              <span>CPU {i}</span>
              <div>
                <i style={{ width: Math.min(100, Math.max(0, v)) + '%' }} data-hot={v >= 90} />
              </div>
              <strong>{qty(v, '%', 1)}</strong>
            </div>
          ))}
          {!h.cores?.length && <p className="hl-note">Waiting for CPU counters</p>}
        </Panel>
        <Panel title="Resource pressure">
          <Details
            items={[
              ['SoftIRQ time', qty(h.softIRQ, '%')],
              ['I/O wait', qty(h.ioWait, '%')],
              ['Softnet drops · last interval', qty(h.softDrops)],
              ['Memory available / total', bytes(h.available) + ' / ' + bytes(h.memory)],
              ['Swap free / total', bytes(h.swapFree) + ' / ' + bytes(h.swap)],
              ['History disk free / total', bytes(h.diskFree) + ' / ' + bytes(h.disk)],
            ]}
          />
        </Panel>
      </div>
      <History view="system" now={d.now} />
    </>
  )
}

function Hardware({ feed }: { feed: ReturnType<typeof useHealthFeed> }) {
  const d = feed.data!
  return (
    <>
      <Panel
        title="PCIe error counters"
        note="Cumulative root-port counters. Corrected errors alone do not indicate an outage."
      >
        {d.host.pci?.length ? (
          <div className="hl-scroll">
            <table className="hl-table">
              <thead>
                <tr>
                  <th>Root port</th>
                  <th>Attached driver</th>
                  <th>Corrected</th>
                  <th>Non-fatal</th>
                  <th>Fatal</th>
                </tr>
              </thead>
              <tbody>
                {d.host.pci.map((v) => (
                  <tr key={v.address}>
                    <td>{v.address}</td>
                    <td>{v.device || '—'}</td>
                    <td>{qty(v.corrected)}</td>
                    <td>{qty(v.nonFatal)}</td>
                    <td>{qty(v.fatal)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="hl-empty">No PCIe AER counters available</p>
        )}
      </Panel>
      <div className="hl-grid">
        <Panel title="Network adapters" extra={<Link to="/network/interfaces">Counters →</Link>}>
          {Object.entries(d.interfaces).map(([key, n]) => (
            <div className="hl-check" key={key}>
              <div>
                <strong>
                  {key.toUpperCase()} · {n.name}
                </strong>
                <small>{[n.driver, n.bus, n.power].filter(Boolean).join(' · ')}</small>
              </div>
              <Badge state={n.link} />
            </div>
          ))}
          <Details
            items={[
              ['Kernel events', <Badge state={d.checks['collector.kernel']?.status} />],
              ['Max temperature', qty(d.host.temperature, ' °C')],
            ]}
          />
        </Panel>
        <Recent feed={feed} scope={/^hardware\./} />
      </div>
    </>
  )
}

function Runtime({ data: d }: { data: HealthData }) {
  const h = d.host
  return (
    <>
      <Summary
        items={[
          ['Go heap', bytes(h.heap), 'Allocated objects'],
          ['Goroutines', qty(h.goroutines)],
          ['GC cycles', qty(h.gcs), 'Since process start'],
          ['GC pause', qty(h.pause, ' ms'), 'Longest in last interval'],
        ]}
      />
      <div className="hl-grid">
        <Panel title="Home Router process">
          <Details
            items={[
              ['Heap allocated', bytes(h.heap)],
              ['Go runtime reserved', bytes(h.sys)],
              ['File descriptors', qty(h.fd) + ' / ' + qty(h.fdLimit)],
              ['Collector started', date(d.started)],
              ['Retention', d.days + ' days'],
              ['Missed writes', qty(d.dropped)],
            ]}
          />
        </Panel>
        <Checks title="Runtime & collectors" data={d} prefixes={['runtime', 'collector']} />
      </div>
    </>
  )
}

function Uptime({ d }: { d: HealthData | null }) {
  const uptime = usePanelPolling(getUptime, 10000)
  return (
    <Panel title="Uptime" extra={d && <span className="hl-note">Linux {d.host.kernel}</span>}>
      {uptime.error && (
        <p role="alert" className="hl-alert">
          Service uptime unavailable
        </p>
      )}
      <Details
        items={[
          ['Router service uptime', uptime.data ? duration(uptime.data.uptimeSeconds * 1000) : '—'],
          ['Start time', uptime.data ? new Date(uptime.data.startTime).toLocaleString('en-GB') : '—'],
          ...(d
            ? ([
                ['Host uptime', duration(d.host.uptime * 1000)],
                ['Clock synchronization', <Badge state={d.host.ntp} />],
                ['Health history', d.persistent ? 'On disk' : 'Memory only'],
              ] as [string, React.ReactNode][])
            : []),
        ]}
      />
    </Panel>
  )
}

export default function SystemPage() {
  const feed = useHealthFeed()
  const page = useLocation().pathname.split('/')[2] || ''
  const d = feed.data
  return (
    <HealthPage title="System" tabs={tabs} feed={feed}>
      {page === 'configuration' ? (
        <Config />
      ) : !d ? (
        <Uptime d={null} />
      ) : page === 'resources' ? (
        <Resources data={d} />
      ) : page === 'hardware' ? (
        <Hardware feed={feed} />
      ) : page === 'runtime' ? (
        <Runtime data={d} />
      ) : (
        <>
          <Utilization data={d} />
          <div className="hl-grid">
            <Uptime d={d} />
            <Recent feed={feed} scope={scope} />
          </div>
          <Checks
            title="Host checks"
            data={d}
            prefixes={['system']}
            extra={<Link to="/system/resources">View resources →</Link>}
          />
        </>
      )}
    </HealthPage>
  )
}

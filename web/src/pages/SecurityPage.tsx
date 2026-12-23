import { NavLink, useLocation } from 'react-router-dom'
import PageHeader from '../design-system/PageHeader'
import RouteTabs from '../design-system/RouteTabs'
import SecurityConsole from './security/Console'
import './security/console.css'
import { useCallback, useState } from 'react'
import { Alert, Card, Statistic, Row, Col, Table, Button, Tag } from 'antd'
import {
  AlertOutlined,
  UserOutlined,
  StopOutlined,
  ReloadOutlined,
  CloudDownloadOutlined,
  CloudUploadOutlined,
} from '@ant-design/icons'
import { usePolling } from '../hooks/usePolling'
import { getMonitorStats, getTraffic, getConnections } from '../api/client'
import type { HostTraffic, EndpointStat, ConnEntry } from '../api/types'
import TrafficMap from '../components/monitor/TrafficMap'
import AccessLogTable from '../components/monitor/AccessLogTable'
import LiveAccessStream from '../components/monitor/LiveAccessStream'

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(1024))
  return `${(bytes / Math.pow(1024, i)).toFixed(1)} ${units[i]}`
}

function TrafficTab() {
  const fetcher = useCallback(() => getTraffic(), [])
  const { data: traffic, refresh, error } = usePolling(fetcher, 5000)

  if (error) return <Alert type="error" message="Connection data unavailable" />
  const hostColumns = [
    {
      title: 'Host',
      key: 'host',
      render: (_: unknown, r: HostTraffic) => (r.hostname ? `${r.hostname} (${r.ip})` : r.ip),
    },
    {
      title: 'Sent',
      dataIndex: 'bytesSent',
      key: 'sent',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
      sorter: (a: HostTraffic, b: HostTraffic) => a.bytesSent - b.bytesSent,
    },
    {
      title: 'Received',
      dataIndex: 'bytesRecv',
      key: 'recv',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
      sorter: (a: HostTraffic, b: HostTraffic) => a.bytesRecv - b.bytesRecv,
    },
    {
      title: 'Total',
      key: 'total',
      render: (_: unknown, r: HostTraffic) =>
        r.bytesMissing ? 'N/A' : formatBytes(r.bytesSent + r.bytesRecv),
      sorter: (a: HostTraffic, b: HostTraffic) =>
        a.bytesSent + a.bytesRecv - (b.bytesSent + b.bytesRecv),
      defaultSortOrder: 'descend' as const,
    },
    { title: 'Connections', dataIndex: 'connections', key: 'conns' },
  ]

  const destColumns = [
    {
      title: 'Destination',
      key: 'ip',
      render: (_: unknown, r: EndpointStat) => {
        const label = r.domain || r.org
        return label ? (
          <span title={r.ip}>
            {r.domain ? 'DNS estimate · ' : ''}
            {label}
          </span>
        ) : (
          r.ip
        )
      },
    },
    { title: 'Port', dataIndex: 'port', key: 'port' },
    {
      title: 'Protocol',
      dataIndex: 'protocol',
      key: 'proto',
      render: (v: string) => v.toUpperCase(),
    },
    {
      title: 'Sent',
      dataIndex: 'bytesSent',
      key: 'sent',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
    },
    {
      title: 'Received',
      dataIndex: 'bytesRecv',
      key: 'recv',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
    },
    {
      title: 'Total',
      key: 'total',
      render: (_: unknown, r: EndpointStat) =>
        r.bytesMissing ? 'N/A' : formatBytes(r.bytesSent + r.bytesRecv),
    },
    { title: 'Connections', dataIndex: 'connections', key: 'conns' },
  ]

  const expandedRowRender = (record: HostTraffic) => (
    <Table
      scroll={{ x: 760 }}
      dataSource={record.topDestinations || []}
      columns={destColumns}
      rowKey={(_, i) => String(i)}
      size="small"
      pagination={false}
    />
  )

  return (
    <div>
      <Row gutter={[16, 12]} className="mb-4">
        <Col xs={24} sm={8}>
          <Card size="small">
            <Statistic
              title="Active LAN flows · Sent"
              value={traffic?.bytesMissing ? 'N/A' : formatBytes(traffic?.totalSent ?? 0)}
              prefix={<CloudUploadOutlined />}
            />
          </Card>
        </Col>
        <Col xs={24} sm={8}>
          <Card size="small">
            <Statistic
              title="Active LAN flows · Received"
              value={traffic?.bytesMissing ? 'N/A' : formatBytes(traffic?.totalRecv ?? 0)}
              prefix={<CloudDownloadOutlined />}
            />
          </Card>
        </Col>
        <Col xs={24} sm={8}>
          <Card size="small">
            <Statistic title="Active Connections" value={traffic?.totalConnections ?? 0} />
          </Card>
        </Col>
      </Row>

      <div className="mb-2 flex justify-between items-center">
        <h4 className="router-heading">Per-Host Traffic</h4>
        <Button icon={<ReloadOutlined />} size="small" onClick={refresh}>
          Refresh
        </Button>
      </div>
      <Table
        scroll={{ x: 640 }}
        dataSource={traffic?.hosts || []}
        columns={hostColumns}
        rowKey="ip"
        size="small"
        expandable={{ expandedRowRender }}
        pagination={false}
      />

      <h4 className="router-heading" style={{ marginBlock: 'var(--router-space-6) var(--router-space-2)' }}>Top Destinations (All Hosts)</h4>
      <Table
        scroll={{ x: 760 }}
        dataSource={traffic?.topDestinations || []}
        columns={destColumns}
        rowKey={(_, i) => String(i)}
        size="small"
        pagination={false}
      />
    </div>
  )
}

function ConnectionsTab() {
  const fetcher = useCallback(() => getConnections(), [])
  const { data, refresh, error } = usePolling(fetcher, 5000)
  if (error) return <Alert type="error" message="Connection data unavailable" />

  const columns = [
    { title: 'Source IP', dataIndex: 'srcIp', key: 'src' },
    {
      title: 'Destination',
      key: 'dst',
      render: (_: unknown, r: ConnEntry) => {
        const label = r.dstDomain || r.dstOrg
        return label ? (
          <span title={r.dstIp}>
            {r.dstDomain ? 'DNS estimate · ' : ''}
            {label}
          </span>
        ) : (
          r.dstIp
        )
      },
    },
    { title: 'Dest Port', dataIndex: 'dstPort', key: 'dport' },
    {
      title: 'Protocol',
      dataIndex: 'protocol',
      key: 'proto',
      render: (v: string) => v.toUpperCase(),
    },
    {
      title: 'State',
      dataIndex: 'state',
      key: 'state',
      render: (v: string) => (
        <Tag color={v === 'ESTABLISHED' ? 'success' : v === 'TIME_WAIT' ? 'warning' : 'default'}>{v}</Tag>
      ),
    },
    {
      title: 'Sent',
      dataIndex: 'bytesSent',
      key: 'sent',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
      sorter: (a: ConnEntry, b: ConnEntry) => a.bytesSent - b.bytesSent,
    },
    {
      title: 'Received',
      dataIndex: 'bytesRecv',
      key: 'recv',
      render: (v: number, r: { bytesMissing?: boolean }) => (r.bytesMissing ? 'N/A' : formatBytes(v)),
      sorter: (a: ConnEntry, b: ConnEntry) => a.bytesRecv - b.bytesRecv,
    },
  ]

  return (
    <div>
      <div className="mb-4">
        <Button icon={<ReloadOutlined />} size="small" onClick={refresh}>
          Refresh
        </Button>
      </div>
      <Table
        scroll={{ x: 820 }}
        dataSource={data || []}
        columns={columns}
        rowKey={(_, i) => String(i)}
        size="small"
        pagination={{ pageSize: 50 }}
      />
    </div>
  )
}

const tabs = [
  ['overview', 'Overview'], ['alerts', 'Alerts'], ['events', 'Events'], ['rules', 'Detection rules'],
  ['sessions', 'Sessions'], ['map', 'Traffic Map'], ['traffic', 'Traffic'], ['connections', 'Connections'],
  ['live', 'Live Monitor'], ['log', 'Access Log'],
]

export default function SecurityPage() {
  const path = useLocation().pathname.split('/')[2] || 'map'
  return (
    <section className="router-page soc">
      <PageHeader title="Security" />
      <RouteTabs label="Security pages">
        {tabs.map(([key, label]) => (
          <NavLink key={key} end={key === 'map'} to={key === 'map' ? '/security' : '/security/' + key}>
            {label}
          </NavLink>
        ))}
      </RouteTabs>
      {tabs.slice(0, 5).some(([key]) => key === path)
        ? <SecurityConsole page={path} />
        : <MonitorTabs activeTab={path} />}
    </section>
  )
}

function MonitorTabs({ activeTab }: { activeTab: string }) {
  const statsFetcher = useCallback(() => getMonitorStats(), [])
  const { data: stats, error: statsError } = usePolling(statsFetcher, 5000)

  return (
    <div className="router-stack security-page">
      {statsError && <Alert type="error" message="Statistics unavailable" />}
      <Row gutter={[16, 12]}>
        <Col xs={12} sm={8}>
          <Card>
            <Statistic
              title="WAN Observations (buffer, ≤24h)"
              value={stats?.totalEvents ?? '—'}
              prefix={<AlertOutlined />}
            />
          </Card>
        </Col>
        <Col xs={12} sm={8}>
          <Card>
            <Statistic
              title="Unique Source IPs"
              value={stats?.uniqueSourceIps ?? '—'}
              prefix={<UserOutlined />}
            />
          </Card>
        </Col>
        <Col xs={24} sm={8}>
          <Card>
            <Statistic
              title="Top Observed Source"
              value={stats?.topSourceIps?.[0]?.name ?? '-'}
              suffix={stats?.topSourceIps?.[0] ? `(${stats.topSourceIps[0].count})` : ''}
              prefix={<StopOutlined />}
            />
          </Card>
        </Col>
      </Row>

      <Card className="security-panel">
        {activeTab==='traffic'?<TrafficTab/>:activeTab==='connections'?<ConnectionsTab/>:activeTab==='live'?<LiveAccessStream/>:activeTab==='log'?<AccessLogTable/>:<TrafficMap/>}
      </Card>
    </div>
  )
}

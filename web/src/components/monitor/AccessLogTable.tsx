import { useCallback, useState } from 'react'
import { Alert, Segmented, Table, Input, Space, Button, Tag } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { usePolling } from '../../hooks/usePolling'
import { getAccessLog } from '../../api/client'
import type { AccessEntry } from '../../api/types'
import FirewallVerdict, { ConnectionResult } from './FirewallVerdict'

function CountryFlag({ code }: { code?: string; country?: string }) {
  return code && <Tag>{code === 'XX' ? 'Private' : code === '??' ? 'Unknown' : code}</Tag>
}

export default function AccessLogTable() {
  const [sourceIP, setSourceIP] = useState('')
  const [destPort, setDestPort] = useState('')

  const [kind, setKind] = useState('wan')
  const [cursors, setCursors] = useState<string[]>([])
  const fetcher = useCallback(() => {
    const params: Record<string, string> = {
      limit: '200',
      kind,
      hours: '168',
      before: cursors[cursors.length - 1] || '',
    }
    if (sourceIP) params.source_ip = sourceIP
    if (destPort) params.dest_port = destPort
    return getAccessLog(params)
  }, [sourceIP, destPort, kind, cursors])

  const { data, refresh, error } = usePolling(fetcher, 10000)

  const columns = [
    {
      title: 'Time',
      dataIndex: 'timestamp',
      key: 'time',
      width: 190,
      render: (v: string) => (
        <span style={{ whiteSpace: 'nowrap' }}>{new Date(v).toLocaleString('en-GB')}</span>
      ),
    },
    {
      title: 'Source',
      key: 'src',
      width: 200,
      render: (_: unknown, r: AccessEntry) => (
        <div>
          <Tag>{r.kind}</Tag>
          <span>{r.sourceIp}{r.sourcePort > 0 && `:${r.sourcePort}`}</span>
          <CountryFlag code={r.countryCode} country={r.country} />
          {r.org && <div className="text-xs text-router-muted">{r.org}</div>}
          {r.viaProxy && <div className="text-xs text-router-accent">via {r.viaProxy}</div>}
        </div>
      ),
    },
    {
      title: 'Destination',
      key: 'dest',
      render: (_: unknown, r: AccessEntry) => (
        <span>
          {r.destIp && <span className="mr-1 text-router-muted">{r.destIp}</span>}
          <span>
            {r.service && r.service + ' · '}
            {r.destPort}
          </span>
          {r.portName && <span className="ml-1 text-router-muted">({r.portName})</span>}
        </span>
      ),
    },
    {
      title: 'Request (Host / method)',
      key: 'request',
      render: (_: unknown, r: AccessEntry) => {
        if (!r.host && !r.url) return <span className="text-router-muted">-</span>
        return (
          <div>
            {r.host && <span className="font-medium">{r.host}</span>}
            {r.url && <div className="text-xs text-router-muted break-all">{r.url}</div>}
          </div>
        )
      },
    },
    {
      title: 'Protocol',
      dataIndex: 'protocol',
      key: 'proto',
      width: 80,
      render: (v: string) => v.toUpperCase(),
    },
    {
      title: 'Verdict',
      key: 'action',
      width: 108,
      render: (_: unknown, entry: AccessEntry) => <FirewallVerdict entry={entry} />,
    },
    ...(kind === 'wan' ? [{
      title: 'Connection',
      key: 'connection',
      width: 160,
      render: (_: unknown, entry: AccessEntry) => <ConnectionResult entry={entry} />,
    }] : []),
  ]

  return (
    <div>
      {error && <Alert type="warning" className="mb-4" message="History unavailable" />}
      <Space wrap className="mb-4">
        <Segmented
          value={kind}
          options={[
            { label: 'WAN · 7d', value: 'wan' },
            { label: 'Requests · 7d', value: 'request' },
          ]}
          onChange={(v) => {
            setKind(v)
            setCursors([])
          }}
        />
        <Input
          placeholder="Filter by Source IP"
          value={sourceIP}
          onChange={(e) => {
            setSourceIP(e.target.value)
            setCursors([])
          }}
          allowClear
          style={{ width: 200 }}
        />
        <Input
          placeholder="Filter by Dest Port"
          value={destPort}
          onChange={(e) => {
            setDestPort(e.target.value)
            setCursors([])
          }}
          allowClear
          style={{ width: 160 }}
        />
        <Button icon={<ReloadOutlined />} onClick={refresh}>
          Refresh
        </Button>
        <Space>
          <Button disabled={!cursors.length} onClick={() => setCursors((c) => c.slice(0, -1))}>
            Newer
          </Button>
          <Button
            disabled={data?.length !== 200}
            onClick={() => setCursors((c) => [...c, data![199].eventId])}
          >
            Older
          </Button>
        </Space>
      </Space>
      <Table
        key={cursors.length}
        scroll={{ x: kind === 'wan' ? 1060 : 900 }}
        dataSource={data || []}
        columns={columns}
        rowKey="eventId"
        size="small"
        pagination={{ pageSize: 50 }}
      />
    </div>
  )
}

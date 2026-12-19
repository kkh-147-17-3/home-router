import { useCallback, useState } from 'react'
import { Segmented, Table, Input, Space, Button, Tag } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { usePolling } from '../../hooks/usePolling'
import { getAccessLog } from '../../api/client'
import type { AccessEntry } from '../../api/types'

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
        <span style={{ whiteSpace: 'nowrap' }}>{new Date(v).toLocaleString()}</span>
      ),
    },
    {
      title: 'Source',
      key: 'src',
      width: 200,
      render: (_: unknown, r: AccessEntry) => (
        <div>
          <Tag>{r.kind}</Tag>
          <span>{r.sourceIp}</span>
          <CountryFlag code={r.countryCode} country={r.country} />
          {r.org && <div className="text-xs text-gray-400">{r.org}</div>}
          {r.viaProxy && <div className="text-xs text-blue-400">via {r.viaProxy}</div>}
        </div>
      ),
    },
    {
      title: 'Destination',
      key: 'dest',
      render: (_: unknown, r: AccessEntry) => (
        <span>
          {r.destIp && <span className="mr-1 text-gray-500">{r.destIp}</span>}
          <span>
            {r.service && r.service + ' · '}
            {r.destPort}
          </span>
          {r.portName && <span className="ml-1 text-gray-400">({r.portName})</span>}
        </span>
      ),
    },
    {
      title: 'Request (Host / method)',
      key: 'request',
      render: (_: unknown, r: AccessEntry) => {
        if (!r.host && !r.url) return <span className="text-gray-300">-</span>
        return (
          <div>
            {r.host && <span className="font-medium">{r.host}</span>}
            {r.url && <div className="text-xs text-gray-400 break-all">{r.url}</div>}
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
      dataIndex: 'action',
      key: 'action',
      width: 80,
      render: (v: string) => (
        <Tag
          color={v === 'DROP' ? 'red' : v === 'ACCEPT' ? 'green' : v === 'FORWARD' ? 'blue' : 'default'}
        >
          {v}
        </Tag>
      ),
    },
  ]

  return (
    <div>
      {error && <div role="alert">History unavailable</div>}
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
        scroll={{ x: 900 }}
        dataSource={data || []}
        columns={columns}
        rowKey="eventId"
        size="small"
        pagination={{ pageSize: 50 }}
      />
    </div>
  )
}

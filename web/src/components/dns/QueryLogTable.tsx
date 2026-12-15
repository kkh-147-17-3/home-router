import { useState, useCallback } from 'react'
import { Table, Tag, Input, Switch, Space, Button } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { usePolling } from '../../hooks/usePolling'
import { getDNSQueryLog } from '../../api/client'
import type { QueryEntry } from '../../api/types'

export default function QueryLogTable() {
  const [blockedOnly, setBlockedOnly] = useState(false)
  const [domain, setDomain] = useState('')

  const [cursors, setCursors] = useState<string[]>([])
  const fetcher = useCallback(
    () =>
      getDNSQueryLog({
        limit: 200,
        before: cursors[cursors.length - 1],
        blocked: blockedOnly || undefined,
        domain: domain || undefined,
      }),
    [blockedOnly, domain, cursors]
  )
  const { data: entries, refresh } = usePolling(fetcher, 5000)

  const columns = [
    {
      title: 'Time',
      dataIndex: 'timestamp',
      key: 'time',
      width: 180,
      render: (v: string) => new Date(v).toLocaleTimeString(),
    },
    {
      title: 'Client',
      dataIndex: 'clientIp',
      key: 'client',
      width: 160,
      render: (ip: string, row: QueryEntry) => (row.clientName ? row.clientName + ' (' + ip + ')' : ip),
    },
    { title: 'Domain', dataIndex: 'domain', key: 'domain', ellipsis: true },
    { title: 'Type', dataIndex: 'queryType', key: 'type', width: 60 },
    {
      title: 'Status',
      key: 'status',
      width: 100,
      render: (_: unknown, r: QueryEntry) => {
        if (r.blocked) return <Tag color="red">Blocked</Tag>
        if (r.stale) return <Tag color="orange">Stale</Tag>
        if (r.rcode && r.rcode !== 'NOERROR') return <Tag>{r.rcode}</Tag>
        if (r.cached) return <Tag color="blue">Cached</Tag>
        return <Tag color="green">Allowed</Tag>
      },
    },
    {
      title: 'Time (ms)',
      dataIndex: 'responseTimeMs',
      key: 'rt',
      width: 90,
      render: (v: number) => v.toFixed(1),
    },
  ]

  return (
    <div>
      <Space className="mb-4" wrap>
        <Input.Search
          placeholder="Search domain"
          allowClear
          onSearch={(v) => {
            setDomain(v)
            setCursors([])
          }}
          style={{ width: 250 }}
        />
        <span>
          Blocked only:{' '}
          <Switch
            checked={blockedOnly}
            onChange={(v) => {
              setBlockedOnly(v)
              setCursors([])
            }}
          />
        </span>
        <Button icon={<ReloadOutlined />} onClick={refresh}>
          Refresh
        </Button>
      </Space>
      <Button disabled={!cursors.length} onClick={() => setCursors((c) => c.slice(0, -1))}>
        Newer
      </Button>
      <Button
        disabled={entries?.length !== 200}
        onClick={() => setCursors((c) => [...c, entries![199].eventId])}
      >
        Older
      </Button>
      <Table
        key={cursors.length}
        dataSource={entries || []}
        columns={columns}
        rowKey="eventId"
        size="small"
        pagination={{ pageSize: 50, showSizeChanger: true }}
      />
    </div>
  )
}

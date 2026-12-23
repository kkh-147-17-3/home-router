import DNSResultTag from './DNSResultTag'
import { useState, useCallback } from 'react'
import { Table, Input, Switch, Space, Button } from 'antd'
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
      render: (v: string) => new Date(v).toLocaleTimeString('en-GB'),
    },
    {
      title: 'Client',
      dataIndex: 'clientIp',
      key: 'client',
      width: 160,
      render: (ip: string, row: QueryEntry) => (row.clientName ? row.clientName + ' (' + ip + ')' : ip),
    },
    { title: 'Domain', dataIndex: 'domain', key: 'domain', className: 'break-all' },
    { title: 'Type', dataIndex: 'queryType', key: 'type', width: 60 },
    {
      title: 'Status',
      key: 'status',
      width: 155,
      render: (_: unknown, entry: QueryEntry) => <DNSResultTag entry={entry} />,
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
    <div className="router-panel">
      <Space className="mb-4" wrap>
        <Input.Search
          placeholder="Search domain"
          allowClear
          onSearch={(v) => {
            setDomain(v)
            setCursors([])
          }}
          style={{ width: 248, maxWidth: '100%' }}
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
        <Space>
          <Button disabled={!cursors.length} onClick={() => setCursors((c) => c.slice(0, -1))}>
            Newer
          </Button>
          <Button
            disabled={entries?.length !== 200}
            onClick={() => setCursors((c) => [...c, entries![199].eventId])}
          >
            Older
          </Button>
        </Space>
      </Space>
      <Table
        key={cursors.length}
        scroll={{ x: 900 }}
        tableLayout="fixed"
        dataSource={entries || []}
        columns={columns}
        rowKey="eventId"
        size="small"
        pagination={{ pageSize: 50, showSizeChanger: true }}
      />
    </div>
  )
}

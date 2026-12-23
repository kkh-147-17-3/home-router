import DNSResultTag from '../dns/DNSResultTag'
import { useState, useRef, useEffect } from 'react'
import { Alert, Table, Button, Space, Switch, Tag } from 'antd'
import { PauseOutlined, CaretRightOutlined, ClearOutlined } from '@ant-design/icons'
import { useSSE } from '../../hooks/useSSE'
import type { QueryEntry } from '../../api/types'

export default function LiveDNSStream() {
  const [enabled, setEnabled] = useState(true)
  const [blockedOnly, setBlockedOnly] = useState(false)
  const tableRef = useRef<HTMLDivElement>(null)

  const {
    data: entries,
    connected,
    gap,
    clear,
  } = useSSE<QueryEntry>('/api/sse/dns-querylog', { enabled })

  const filtered = blockedOnly ? entries.filter((e) => e.blocked) : entries
  const display = filtered.slice().reverse() // newest first

  useEffect(() => {
    if (tableRef.current) {
      const tbody = tableRef.current.querySelector('.ant-table-body')
      if (tbody) tbody.scrollTop = 0
    }
  }, [entries])

  const columns = [
    {
      title: 'Time',
      dataIndex: 'timestamp',
      key: 'time',
      width: 100,
      render: (v: string) => new Date(v).toLocaleTimeString('en-GB'),
    },
    { title: 'Client', dataIndex: 'clientIp', key: 'client', width: 130 },
    { title: 'Domain', dataIndex: 'domain', key: 'domain', className: 'break-all' },
    { title: 'Type', dataIndex: 'queryType', key: 'type', width: 60 },
    {
      title: 'Status',
      key: 'status',
      width: 155,
      render: (_: unknown, entry: QueryEntry) => <DNSResultTag entry={entry} />,
    },
  ]

  return (
    <div className="router-panel" ref={tableRef}>
      <Space className="mb-4" wrap>
        <Button
          icon={enabled ? <PauseOutlined /> : <CaretRightOutlined />}
          onClick={() => setEnabled(!enabled)}
        >
          {enabled ? 'Pause' : 'Resume'}
        </Button>
        <Button icon={<ClearOutlined />} onClick={clear}>
          Clear
        </Button>
        <span>
          Blocked only: <Switch checked={blockedOnly} onChange={setBlockedOnly} size="small" />
        </span>
        <Tag color={connected ? 'success' : 'error'}>{connected ? 'Connected' : 'Disconnected'}</Tag>
        <span className="text-router-muted text-sm">{entries.length} entries</span>
      </Space>
      {gap && <Alert type="warning" className="mb-4" message="Stream gap · Check saved history" />}
      <Table
        dataSource={display}
        columns={columns}
        rowKey={(_, i) => String(i)}
        size="small"
        pagination={false}
        scroll={{ x: 700, y: 'calc(100vh - 300px)' }}
        rowClassName={(r) => (r.blocked ? 'bg-router-danger-bg' : '')}
      />
    </div>
  )
}

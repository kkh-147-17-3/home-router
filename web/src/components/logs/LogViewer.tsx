import { useState, useCallback } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Alert, Table, Select, Input, Button, Space, Tag } from 'antd'
import { SearchOutlined, ReloadOutlined } from '@ant-design/icons'
import { usePolling } from '../../hooks/usePolling'
import { getSystemLogs } from '../../api/client'
import type { LogEntry } from '../../api/types'

const units = [
  { value: 'home-router', label: 'home-router' },
  { value: 'systemd-networkd', label: 'systemd-networkd' },
  { value: 'systemd-resolved', label: 'systemd-resolved' },
  { value: 'systemd-timesyncd', label: 'systemd-timesyncd' },
]

const priorities = [
  { value: '', label: 'All' },
  { value: 'err', label: 'Error' },
  { value: 'warning', label: 'Warning' },
  { value: 'info', label: 'Info' },
  { value: 'debug', label: 'Debug' },
]

const priorityColor: Record<string, string> = {
  emerg: 'error',
  alert: 'error',
  crit: 'error',
  err: 'error',
  warning: 'warning',
  notice: 'processing',
  info: 'processing',
  debug: 'default',
}

export default function LogViewer() {
  const [params, setParams] = useSearchParams()
  const timestamp = Number(params.get('at'))
  const at =
    Number.isSafeInteger(timestamp) && timestamp > 0 && timestamp < 8640000000000000 ? timestamp : undefined
  const [unit, setUnit] = useState('home-router')
  const [lines, setLines] = useState('100')
  const [priority, setPriority] = useState('')
  const [grep, setGrep] = useState('')

  const fetcher = useCallback(
    () => getSystemLogs({ at, unit, lines, priority: priority || undefined, grep: grep || undefined }),
    [at, unit, lines, priority, grep]
  )
  const { data: logs, refresh, error, loading } = usePolling(fetcher, at ? 300000 : 30000)

  const columns = [
    {
      title: 'Time',
      dataIndex: 'timestamp',
      key: 'time',
      width: 200,
      render: (v: string) => (v ? new Date(v).toLocaleString('en-GB') : '-'),
    },
    {
      title: 'Level',
      dataIndex: 'priority',
      key: 'priority',
      width: 90,
      render: (v: string) => <Tag color={priorityColor[v] || 'default'}>{v}</Tag>,
    },
    { title: 'Message', dataIndex: 'message', key: 'message', className: 'break-words' },
  ]

  return (
    <div className="router-panel">
      {at && (
        <Space wrap className="mb-4">
          <strong>Incident window · {new Date(at).toLocaleString('en-GB')} ±3 min</strong>
          <Button size="small" onClick={() => setParams({})}>
            Latest logs
          </Button>
        </Space>
      )}
      {error && <Alert type="error" message="Service logs unavailable" className="mb-4" />}
      <div>
        <Space className="mb-4" wrap>
          <Select value={unit} onChange={setUnit} options={units} style={{ width: 180 }} />
          <Select value={priority} onChange={setPriority} options={priorities} style={{ width: 120 }} />
          <Select
            value={lines}
            onChange={setLines}
            style={{ width: 100 }}
            options={[
              { value: '50', label: '50 lines' },
              { value: '100', label: '100 lines' },
              { value: '500', label: '500 lines' },
            ]}
          />
          <Input
            prefix={<SearchOutlined />}
            placeholder="Filter text"
            value={grep}
            onChange={(e) => setGrep(e.target.value)}
            onPressEnter={refresh}
            style={{ width: 200 }}
            allowClear
          />
          <Button icon={<ReloadOutlined />} onClick={refresh}>
            Refresh
          </Button>
        </Space>
      </div>
      <Table
        loading={loading}
        scroll={{ x: 640 }}
        tableLayout="fixed"
        dataSource={logs || []}
        columns={columns}
        rowKey={(_, i) => String(i)}
        size="small"
        pagination={{ pageSize: 50, showSizeChanger: true }}
      />
    </div>
  )
}

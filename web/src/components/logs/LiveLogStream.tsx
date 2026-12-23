import { useState, useRef, useEffect } from 'react'
import { Select, Button, Space, Switch, Tag } from 'antd'
import { PauseOutlined, CaretRightOutlined, ClearOutlined } from '@ant-design/icons'
import { useSSE } from '../../hooks/useSSE'
import type { LogEntry } from '../../api/types'

const units = [
  { value: 'home-router', label: 'home-router' },
  { value: 'systemd-networkd', label: 'systemd-networkd' },
]

const priorityColor: Record<string, string> = {
  emerg: 'var(--router-console-danger)',
  alert: 'var(--router-console-danger)',
  crit: 'var(--router-console-danger)',
  err: 'var(--router-console-danger)',
  warning: 'var(--router-console-warning)',
  notice: 'var(--router-console-notice)',
  info: 'var(--router-console-info)',
}

export default function LiveLogStream() {
  const [unit, setUnit] = useState('home-router')
  const [enabled, setEnabled] = useState(true)
  const [autoScroll, setAutoScroll] = useState(true)
  const containerRef = useRef<HTMLDivElement>(null)

  const { data: logs, connected, clear } = useSSE<LogEntry>(
    `/api/sse/system-logs?unit=${unit}`,
    { enabled },
  )

  useEffect(() => {
    if (autoScroll && containerRef.current) {
      containerRef.current.scrollTop = containerRef.current.scrollHeight
    }
  }, [logs, autoScroll])

  return (
    <div className="router-panel">
      <Space className="mb-4" wrap>
        <Select value={unit} onChange={(v) => { setUnit(v); clear() }} options={units} style={{ width: 180 }} />
        <Button
          icon={enabled ? <PauseOutlined /> : <CaretRightOutlined />}
          onClick={() => setEnabled(!enabled)}
        >
          {enabled ? 'Pause' : 'Resume'}
        </Button>
        <Button icon={<ClearOutlined />} onClick={clear}>Clear</Button>
        <span>Auto-scroll: <Switch checked={autoScroll} onChange={setAutoScroll} size="small" /></span>
        <Tag color={connected ? 'success' : 'error'}>{connected ? 'Connected' : 'Disconnected'}</Tag>
      </Space>
      <div
        ref={containerRef}
        className="bg-router-console text-router-console-text p-4 rounded-control font-mono text-xs overflow-auto"
        style={{ height: 'calc(100dvh - 328px)', minHeight: 400 }}
      >
        {logs.map((entry, i) => (
          <div key={i} className="leading-5">
            <span className="text-router-console-muted">{entry.timestamp ? new Date(entry.timestamp).toLocaleTimeString('en-GB') : ''}</span>
            {' '}
            <span style={{ color: priorityColor[entry.priority] || 'var(--router-console-muted)' }}>[{entry.priority}]</span>
            {' '}
            <span>{entry.message}</span>
          </div>
        ))}
        {logs.length === 0 && <span className="text-router-console-muted">Waiting for log entries...</span>}
      </div>
    </div>
  )
}

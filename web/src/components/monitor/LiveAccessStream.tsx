import { Alert, Tag, Badge, Button, Table } from 'antd'
import { ClearOutlined } from '@ant-design/icons'
import { useSSE } from '../../hooks/useSSE'
import type { AccessEntry } from '../../api/types'
import FirewallVerdict from './FirewallVerdict'

function CountryFlag({ code }: { code?: string; country?: string }) {
  return code && <Tag>{code === 'XX' ? 'Private' : code === '??' ? 'Unknown' : code}</Tag>
}

export default function LiveAccessStream() {
  const { data, connected, gap, clear } = useSSE<AccessEntry>('/api/sse/access-log', { maxItems: 200 })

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
          <span>{r.sourceIp}</span>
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
          <span>{r.destPort}</span>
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
  ]

  const reversed = [...data].reverse()

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-4">
        <Badge
          status={connected ? 'success' : 'error'}
          text={connected ? 'Connected' : 'Disconnected'}
        />
        <span className="text-router-muted">{data.length} events</span>
        <Button icon={<ClearOutlined />} size="small" onClick={clear}>
          Clear
        </Button>
      </div>
      {gap && <Alert type="warning" className="mb-4" message="Stream gap · Check saved history" />}
      <Table
        dataSource={reversed}
        columns={columns}
        rowKey="eventId"
        size="small"
        pagination={false}
        scroll={{ x: 900, y: 500 }}
      />
    </div>
  )
}

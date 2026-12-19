import { Tag, Badge, Button, Table } from 'antd'
import { ClearOutlined } from '@ant-design/icons'
import { useSSE } from '../../hooks/useSSE'
import type { AccessEntry } from '../../api/types'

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
          <span>{r.destPort}</span>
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

  const reversed = [...data].reverse()

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-4">
        <Badge
          status={connected ? 'success' : 'error'}
          text={connected ? 'Connected' : 'Disconnected'}
        />
        <span className="text-gray-500">{data.length} events</span>
        <Button icon={<ClearOutlined />} size="small" onClick={clear}>
          Clear
        </Button>
      </div>
      {gap && <div role="alert">Stream gap · Check saved history</div>}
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

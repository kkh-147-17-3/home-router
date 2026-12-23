import { useCallback, useState } from 'react'
import { Alert, Tabs, Spin } from 'antd'
import PageHeader from '../design-system/PageHeader'
import { usePolling } from '../hooks/usePolling'
import { getDNSStats, getDNSCacheStats, getDNSBlockerStats, getWhitelist } from '../api/client'
import QueryLogTable from '../components/dns/QueryLogTable'
import DNSStatsView from '../components/dns/DNSStatsView'
import BlocklistView from '../components/dns/BlocklistView'
import WhitelistTable from '../components/dns/WhitelistTable'

export default function DNSPage() {
  const fetchStats = useCallback(() => getDNSStats(), [])
  const fetchCache = useCallback(() => getDNSCacheStats(), [])
  const fetchBlocker = useCallback(() => getDNSBlockerStats(), [])
  const fetchWhitelist = useCallback(() => getWhitelist(), [])
  const { data: stats, loading, error } = usePolling(fetchStats, 10000)
  const { data: cacheStats } = usePolling(fetchCache, 10000)
  const {
    data: blockerStats,
    refresh: refreshBlocker,
    error: blockerError,
  } = usePolling(fetchBlocker, 10000)
  const { data: whitelist, refresh: refreshWhitelist } = usePolling(fetchWhitelist, 30000)
  const [tab, setTab] = useState('querylog')

  return (
    <div className="router-page">
      <PageHeader title="DNS">
        {blockerStats && blockerStats.sources > 0 && (
          <span className="text-router-muted">
            Last successful reload ·{' '}
            {blockerStats.lastSuccess.startsWith('0001')
              ? '—'
              : new Date(blockerStats.lastSuccess).toLocaleString('en-GB')}
          </span>
        )}
      </PageHeader>
      {blockerStats?.failed && (
        <Alert type="warning" message="Blocklist update failed · Last successful list retained" />
      )}
      {error ? (
        <Alert type="error" message="DNS disabled or unavailable" />
      ) : loading ? (
        <Spin />
      ) : (
        <Tabs
          destroyOnHidden
          activeKey={tab}
          onChange={setTab}
          items={[
            { key: 'querylog', label: 'Query Log', children: <QueryLogTable /> },
            {
              key: 'stats',
              label: 'Statistics',
              children: stats && (
                <DNSStatsView stats={stats} cacheStats={cacheStats} blockerStats={blockerStats} />
              ),
            },
            {
              key: 'blocklist',
              label: 'Blocklists',
              children: (
                <BlocklistView
                  sources={whitelist?.sources || []}
                  filters={blockerStats?.filters}
                  onRefresh={refreshBlocker}
                  error={blockerError}
                />
              ),
            },
            {
              key: 'whitelist',
              label: 'Whitelist',
              children: <WhitelistTable entries={whitelist?.entries || []} onRefresh={refreshWhitelist} />,
            },
          ]}
        />
      )}
    </div>
  )
}

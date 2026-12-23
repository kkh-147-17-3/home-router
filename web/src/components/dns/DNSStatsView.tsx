import type { QueryLogStats, CacheStats, BlockerStats } from '../../api/types'
import StatsCard from '../dashboard/StatsCard'
import HourlyQueryChart from '../dashboard/HourlyQueryChart'
import QueryRanking from '../dashboard/QueryRanking'
import '../dashboard/dashboard.css'

interface Props {
  stats: QueryLogStats
  cacheStats: CacheStats | null
  blockerStats: BlockerStats | null
}

export default function DNSStatsView({ stats, cacheStats, blockerStats }: Props) {
  return (
    <div className="router-stack dashboard" lang="en">
      <dl className="dashboard-stats router-panel dashboard-panel">
        <StatsCard title="DNS queries" value={stats.totalQueries} />
        <StatsCard title="Blocked" value={stats.blockedQueries} />
        <StatsCard title="Cache hit ratio" value={cacheStats ? `${cacheStats.hitRatio.toFixed(1)}%` : '—'} />
        <StatsCard title="Blocked domains" value={blockerStats?.totalDomains ?? '—'} />
      </dl>
      <HourlyQueryChart hourly={stats.hourly} />
      <div className="dashboard-rankings">
        <QueryRanking kind="domains" data={stats.topBlocked} />
        <QueryRanking kind="clients" data={stats.topClients} />
      </div>
    </div>
  )
}

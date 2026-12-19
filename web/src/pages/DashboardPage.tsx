import { Spin } from 'antd'
import { usePolling } from '../hooks/usePolling'
import { getDashboard, getDNSStats } from '../api/client'
import StatsCard from '../components/dashboard/StatsCard'
import HourlyQueryChart from '../components/dashboard/HourlyQueryChart'
import BlockedPieChart from '../components/dashboard/BlockedPieChart'
import QueryRanking from '../components/dashboard/QueryRanking'
import '../components/dashboard/dashboard.css'

const clock = new Intl.DateTimeFormat('en-GB', { timeStyle: 'medium' })

export default function DashboardPage() {
  const { data: dash, loading, error, updated } = usePolling(getDashboard)
  const dns = usePolling(getDNSStats)
  const stats = dns.data

  if (error) return <div role="alert">Dashboard unavailable · {error}</div>
  if (loading || !dash) return <Spin className="flex justify-center mt-20" size="large" />

  const dnsUnavailable = dns.error && !dash.dnsEnabled
  const lastUpdate = stats && !dns.error ? Math.min(updated, dns.updated) : updated

  return (
    <div className="dashboard" lang="en">
      <header className="dashboard-header">
        <h1>Dashboard</h1>
        <div className="dashboard-update" data-warning={!!dns.error}>
          Updated <time dateTime={new Date(lastUpdate).toISOString()}>{clock.format(lastUpdate)}</time>
        </div>
      </header>

      <dl className="dashboard-stats dashboard-panel">
        <StatsCard title="WAN IP" value={dash.wanIp || 'N/A'} />
        <StatsCard title="Active leases" value={dash.activeLeases} />
        <StatsCard title="DNS queries" value={dnsUnavailable ? '—' : dash.totalQueries} />
        <StatsCard title="Block rate" value={dnsUnavailable ? '—' : `${dash.blockRate.toFixed(1)}%`} />
      </dl>

      {dns.error ? (
        <p className="dashboard-panel dashboard-message" role="alert">
          {dnsUnavailable ? 'DNS is disabled or unavailable' : 'DNS statistics unavailable'} · Retrying automatically
        </p>
      ) : !stats ? (
        <p className="dashboard-message" role="status">Loading DNS statistics…</p>
      ) : (
        <>
          <div className="dashboard-charts">
            <HourlyQueryChart hourly={stats.hourly} />
            <BlockedPieChart total={stats.totalQueries} blocked={stats.blockedQueries} />
          </div>
          <div className="dashboard-rankings">
            <QueryRanking kind="domains" data={stats.topBlocked} />
            <QueryRanking kind="clients" data={stats.topClients} />
          </div>
        </>
      )}
    </div>
  )
}

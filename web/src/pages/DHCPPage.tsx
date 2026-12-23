import { useCallback, useState } from 'react'
import { Alert, Tabs, Spin } from 'antd'
import PageHeader from '../design-system/PageHeader'
import { usePolling } from '../hooks/usePolling'
import { getDHCPLeases, getDHCPPool, getDHCPStaticLeases } from '../api/client'
import ActiveLeasesTable from '../components/dhcp/ActiveLeasesTable'
import StaticLeasesTable from '../components/dhcp/StaticLeasesTable'
import PoolInfoCard from '../components/dhcp/PoolInfoCard'

export default function DHCPPage() {
  const fetchLeases = useCallback(() => getDHCPLeases(), [])
  const fetchPool = useCallback(() => getDHCPPool(), [])
  const fetchStatic = useCallback(() => getDHCPStaticLeases(), [])
  const { data: leases, loading, error, refresh: refreshLeases } = usePolling(fetchLeases, 10000)
  const { data: pool, error: poolError } = usePolling(fetchPool, 10000)
  const { data: staticLeases, error: staticError, refresh: refreshStatic } = usePolling(fetchStatic, 10000)
  const [tab, setTab] = useState('leases')

  const unavailable = tab === 'leases' ? error : tab === 'static' ? staticError : poolError

  return (
    <div className="router-page">
      <PageHeader title="DHCP" />
      {unavailable && <Alert type="error" message="DHCP data unavailable" />}
      <Tabs activeKey={tab} onChange={setTab} items={[
        {
          key: 'leases',
          label: 'Active Leases',
          children: loading ? <Spin /> : <ActiveLeasesTable leases={leases || []} onRefresh={refreshLeases} />,
        },
        {
          key: 'static',
          label: 'Static Leases',
          children: <StaticLeasesTable leases={staticLeases || []} onRefresh={refreshStatic} />,
        },
        {
          key: 'pool',
          label: 'Pool Settings',
          children: pool ? <PoolInfoCard pool={pool} /> : !poolError && <Spin />,
        },
      ]} />
    </div>
  )
}

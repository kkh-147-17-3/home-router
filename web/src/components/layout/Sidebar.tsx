import {SecurityBadge} from '../../pages/security/feed'
import { useState } from 'react'
import { Drawer, Grid, App } from 'antd'
import {
  LogoutOutlined,
  DashboardOutlined,
  WifiOutlined,
  SafetyOutlined,
  SwapOutlined,
  GlobalOutlined,
  SettingOutlined,
  FileTextOutlined,
  CloudOutlined,
  AlertOutlined,
  MenuOutlined,
} from '@ant-design/icons'
import { NavLink } from 'react-router-dom'

const menuItems = [
  { key: '/dashboard', icon: <DashboardOutlined />, label: 'Dashboard' },
  { key: '/dhcp', icon: <WifiOutlined />, label: 'DHCP' },
  { key: '/dns', icon: <SafetyOutlined />, label: 'DNS' },
  { key: '/port-forward', icon: <SwapOutlined />, label: 'Port forwarding' },
  { key: '/network', icon: <GlobalOutlined />, label: 'Network' },
  { key: '/system', icon: <SettingOutlined />, label: 'System' },
  { key: '/ddns', icon: <CloudOutlined />, label: 'DDNS' },
  { key: '/security', icon: <AlertOutlined />, label: 'Security' },
  { key: '/logs', icon: <FileTextOutlined />, label: 'Logs' },
]

function Brand() {
  return (
    <div className="router-brand">
      <svg width="28" height="28" viewBox="0 0 28 28" aria-hidden="true">
        <path d="M5 5v10M23 5v10" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" />
        <rect x="1" y="12" width="26" height="12" rx="4" fill="currentColor" />
        <path d="M6 18h.1M10 18h.1M17 18h5" stroke="white" strokeWidth="2" strokeLinecap="round" />
      </svg>
      Home Router
    </div>
  )
}

export default function Sidebar({ logout }: { logout: () => void }) {
  const { message } = App.useApp()
  const [open, setOpen] = useState(false)
  const { lg } = Grid.useBreakpoint()
  const close = () => setOpen(false)

  const navigation = (
    <nav className="router-nav" aria-label="Main" lang="en">
      {menuItems.map(({ key, icon, label }) => (
        <NavLink key={key} to={key} aria-label={label} onClick={close}>
          {icon}
          {label}
        </NavLink>
      ))}
      <SecurityBadge close={()=>setOpen(false)} />
      <button
        type="button"
        onClick={async () => {
          try {
            await logout()
          } catch {
            message.error('Logout failed. Please try again.')
          }
        }}
      >
        <LogoutOutlined />
        Log out
      </button>
    </nav>
  )

  if (lg) {
    return (
      <aside className="router-sidebar">
        <Brand />
        {navigation}
      </aside>
    )
  }

  return (
    <header className="router-mobile">
      <Brand />
      <button type="button" aria-label="Open navigation" aria-expanded={open} onClick={() => setOpen(true)}>
        <MenuOutlined />
      </button>
      <Drawer title={<Brand />} placement="left" width={272} open={open} onClose={close}
        styles={{ body: { padding: 16 } }}>
        {navigation}
      </Drawer>
    </header>
  )
}

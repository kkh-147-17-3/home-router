import { useState } from 'react'
import { Layout, Menu, Button, message } from 'antd'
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
} from '@ant-design/icons'
import { useNavigate, useLocation } from 'react-router-dom'

const { Sider } = Layout

const menuItems = [
  { key: '/dashboard', icon: <DashboardOutlined />, label: 'Dashboard' },
  { key: '/dhcp', icon: <WifiOutlined />, label: 'DHCP' },
  { key: '/dns', icon: <SafetyOutlined />, label: 'DNS' },
  { key: '/port-forward', icon: <SwapOutlined />, label: 'Port Forward' },
  { key: '/network', icon: <GlobalOutlined />, label: 'Network' },
  { key: '/system', icon: <SettingOutlined />, label: 'System' },
  { key: '/ddns', icon: <CloudOutlined />, label: 'DDNS' },
  { key: '/security', icon: <AlertOutlined />, label: 'Security' },
  { key: '/logs', icon: <FileTextOutlined />, label: 'Logs' },
]

export default function Sidebar({ logout }: { logout: () => void }) {
  const [small, setSmall] = useState(false)
  const navigate = useNavigate()
  const location = useLocation()

  return (
    <Sider onBreakpoint={setSmall} breakpoint="lg" collapsedWidth="60" className="min-h-screen">
      <div className="text-white text-center py-4 text-lg font-bold">
        {small ? 'HR' : 'Home Router'}
      </div>
      <Menu
        theme="dark"
        mode="inline"
        selectedKeys={[location.pathname]}
        items={menuItems}
        onClick={({ key }) => navigate(key)}
      />
      <Button
        type="text"
        block
        style={{ color: 'white', marginTop: 18 }}
        icon={<LogoutOutlined />}
        title="Logout"
        onClick={async () => {
          try {
            await logout()
          } catch {
            message.error('Logout failed. Please try again.')
          }
        }}
      >
        {small ? null : 'Logout'}
      </Button>
    </Sider>
  )
}

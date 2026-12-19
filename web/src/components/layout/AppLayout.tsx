import { ConfigProvider } from 'antd'
import { Outlet } from 'react-router-dom'
import {SecurityProvider} from '../../pages/security/feed'
import Sidebar from './Sidebar'
import './layout.css'

export default function AppLayout({ logout }: { logout: () => void }) {
  return (
    <ConfigProvider theme={{ token: { colorPrimary: '#006f66', borderRadius: 8 } }}>
      <SecurityProvider><div className="router-layout">
        <Sidebar logout={logout} />
        <main className="router-content">
          <Outlet />
        </main>
      </div></SecurityProvider>
    </ConfigProvider>
  )
}

import { Outlet } from 'react-router-dom'
import { SecurityProvider } from '../../pages/security/feed'
import Sidebar from './Sidebar'
import './layout.css'

export default function AppLayout({ logout }: { logout: () => void }) {
  return (
    <SecurityProvider>
      <div className="router-layout">
        <Sidebar logout={logout} />
        <main className="router-content">
          <Outlet />
        </main>
      </div>
    </SecurityProvider>
  )
}

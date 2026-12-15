import { Layout } from 'antd'
import { Outlet } from 'react-router-dom'
import Sidebar from './Sidebar'

const { Content } = Layout

export default function AppLayout({ logout }: { logout: () => void }) {
  return (
    <Layout className="min-h-screen">
      <Sidebar logout={logout} />
      <Layout>
        <Content className="p-6 bg-gray-50">
          <Outlet />
        </Content>
      </Layout>
    </Layout>
  )
}

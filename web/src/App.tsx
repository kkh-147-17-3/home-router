import { Routes, Route, Navigate } from 'react-router-dom'
import { useAuth } from './hooks/useAuth'
import AppLayout from './components/layout/AppLayout'
import ProtectedRoute from './components/auth/ProtectedRoute'
import LoginPage from './pages/LoginPage'
import DashboardPage from './pages/DashboardPage'
import DHCPPage from './pages/DHCPPage'
import DNSPage from './pages/DNSPage'
import PortForwardPage from './pages/PortForwardPage'
import LogsPage from './pages/LogsPage'
import DDNSPage from './pages/DDNSPage'
import { lazy, Suspense } from 'react'
const SecurityPage = lazy(() => import('./pages/SecurityPage'))
const NetworkPage = lazy(() => import('./pages/NetworkPage'))
const SystemPage = lazy(() => import('./pages/SystemPage'))

export default function App() {
  const auth = useAuth()

  return (
    <Routes>
      <Route path="/login" element={<LoginPage auth={auth} />} />
      <Route element={<ProtectedRoute auth={auth} />}>
        <Route element={<AppLayout logout={auth.logout} />}>
          <Route path="/" element={<Navigate to="/dashboard" replace />} />
          <Route path="/dashboard" element={<DashboardPage />} />
          <Route path="/dhcp" element={<DHCPPage />} />
          <Route path="/dns" element={<DNSPage />} />
          <Route path="/port-forward" element={<PortForwardPage />} />
          <Route path="/network/*" element={<Suspense fallback="Loading…"><NetworkPage /></Suspense>} />
          <Route path="/system/*" element={<Suspense fallback="Loading…"><SystemPage /></Suspense>} />
          <Route path="/logs" element={<LogsPage />} />
          <Route path="/ddns" element={<DDNSPage />} />
          <Route
            path="/security/*"
            element={
              <Suspense fallback="Loading…">
                <SecurityPage />
              </Suspense>
            }
          />
        </Route>
      </Route>
    </Routes>
  )
}

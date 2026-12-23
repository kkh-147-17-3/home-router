import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useState,
  useRef,
  type ReactNode,
} from 'react'
import { Link } from 'react-router-dom'
import { BellOutlined } from '@ant-design/icons'
import { Badge } from 'antd'
import { securityGet } from '../../api/client'
import { usePolling } from '../../hooks/usePolling'

export type Incident = {
  id: string
  status: string
  severity: string
  ruleId: string
  ruleVersion: number
  reason: string
  target: string
  firstAt: number
  lastAt: number
  revision: number
  hits: number
  evidenceCount: number
}
export type Overview = {
  asOf: number
  streamCursor: string
  counts: { severity: string; total: number; fresh: number }[]
  latest: Incident[]
  trend: { at: number; value: number; coverage: number }[]
  countries: { country: string; total: number; level: number }[]
  paths: { eventId: string; alertId: string; severity: string }[]
}
export type Health = {
  enabled: boolean
  available: boolean
  pending: number
  dropped: number
  lastWrite: number
  lag: number
  downSince: number
  components: Record<
    string,
    {
      enabled: boolean
      running: boolean
      checked: number
      lastOK: number
      dropped: number
      since: number
    }
  >
}
type Context = {
  summary: Overview | null
  health: Health | null
  error: boolean
  connected: boolean
  sync: () => void
  tick: number
}
const Feed = createContext<Context>({
  summary: null,
  health: null,
  error: false,
  connected: false,
  sync: () => {},
  tick: 0,
})
export const useSecurity = () => useContext(Feed)
const loadHealth = () => securityGet<Health>('health')
const loadSummary = () => securityGet<Overview>('overview')
export function SecurityProvider({ children }: { children: ReactNode }) {
  const health = usePolling(loadHealth, 10000)
  const enabled = !!health.data?.available
  const summary = usePolling(
    useCallback(() => (enabled ? loadSummary() : Promise.resolve(null)), [enabled]),
    30000
  )
  const [connected, setConnected] = useState(false)
  const [tick, setTick] = useState(0)
  const sync = useCallback(() => {
    void summary.refresh()
    setTick((t) => t + 1)
  }, [summary.refresh])
  const cursor = useRef('')
  const position = summary.data?.streamCursor
  const [epoch, setEpoch] = useState(0)
  // Initial snapshot determines the cursor. A regular poll must not reopen the stream.
  useEffect(() => {
    if (position) cursor.current = position
  }, [position])
  const ready = !!position && enabled
  useEffect(() => {
    if (!ready) return
    const stream = new EventSource(
      '/api/sse/security-alerts?after=' + encodeURIComponent(cursor.current)
    )
    let timer: number | undefined,
      alive = true
    stream.onopen = () => setConnected(true)
    stream.onerror = () => setConnected(false)
    stream.onmessage = () => {
      if (timer == null)
        timer = window.setTimeout(() => {
          timer = undefined
          sync()
        }, 600)
    }
    stream.addEventListener('resync', async () => {
      stream.close()
      setConnected(false)
      try {
        const next = await loadSummary()
        if (alive) {
          cursor.current = next.streamCursor
          sync()
          setEpoch((e) => e + 1)
        }
      } catch {
        if (alive) timer = window.setTimeout(() => setEpoch((e) => e + 1), 5000)
      }
    })
    return () => {
      alive = false
      clearTimeout(timer)
      stream.close()
      setConnected(false)
    }
  }, [ready, sync, epoch])
  return (
    <Feed.Provider
      value={{
        summary: summary.data,
        health: health.data,
        error: !!(health.error || summary.error),
        connected,
        tick,
        sync,
      }}
    >
      {children}
    </Feed.Provider>
  )
}
export function SecurityBadge({ close }: { close: () => void }) {
  const { summary, health, error } = useSecurity()
  if (health?.enabled === false) return null
  const count = summary?.counts?.reduce((n, v) => n + v.fresh, 0) ?? 0
  return (
    <Link to="/security/alerts?status=new" onClick={close}>
      <BellOutlined /> Alerts <Badge count={count} showZero color={count ? 'var(--router-danger)' : 'var(--router-muted)'} />
      {(error || (health && !health.available)) && ' · !'}
    </Link>
  )
}

import { useState, useEffect, useCallback, useRef } from 'react'

export function usePolling<T>(fetcher: () => Promise<T>, intervalMs = 10000) {
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updated, setUpdated] = useState(0)
  const id = useRef(0)
  const busy = useRef(false)
  const refresh = useCallback(async () => {
    if (busy.current) return
    busy.current = true
    const seq = ++id.current
    try {
      const result = await fetcher()
      if (seq === id.current) {
        setData(result)
        setUpdated(Date.now())
        setError(null)
      }
    } catch (e) {
      if (seq === id.current) setError(e instanceof Error ? e.message : 'Request failed')
    } finally {
      if (seq === id.current) {
        setLoading(false)
        busy.current = false
      }
    }
  }, [fetcher])
  useEffect(() => {
    setLoading(true)
    setData(null)
    setUpdated(0)
    void refresh()
    const tick = setInterval(() => {
      if (!document.hidden) void refresh()
    }, intervalMs)
    return () => {
      clearInterval(tick)
      ++id.current
      busy.current = false
    }
  }, [refresh, intervalMs])
  return { data, loading, error, refresh, updated }
}

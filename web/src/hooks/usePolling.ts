import { useState, useEffect, useCallback, useRef } from 'react'

export function usePolling<T>(fetcher: () => Promise<T>, intervalMs = 10000) {
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updated, setUpdated] = useState(0)
  const id = useRef(0)
  const inFlight = useRef<Promise<void> | null>(null)
  const refresh = useCallback(() => {
    // A manual refresh during a poll should wait for the same response.
    if (inFlight.current) return inFlight.current
    const seq = ++id.current
    async function load() {
      try {
        const result = await fetcher()
        if (seq === id.current) {
          setData(result)
          setUpdated(Date.now())
          setError(null)
        }
      } catch (e) {
        if (seq === id.current) setError(e instanceof Error ? e.message : 'Request failed')
      }
    }
    inFlight.current = load().finally(() => {
      if (seq === id.current) {
        setLoading(false)
        inFlight.current = null
      }
    })
    return inFlight.current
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
      inFlight.current = null
    }
  }, [refresh, intervalMs])
  return { data, loading, error, refresh, updated }
}

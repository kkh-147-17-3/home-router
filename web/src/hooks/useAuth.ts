import { useState, useCallback, useEffect } from 'react'
import { isAxiosError } from 'axios'
import { login as apiLogin, checkAuth, logout as apiLogout } from '../api/client'

export interface AuthState {
  authenticated: boolean
  loading: boolean
  error: string | null
  retryAt: number
  login: (password: string) => Promise<void>
  logout: () => void
}

export function useAuth(): AuthState {
  const [authenticated, setAuthenticated] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [retryAt, setRetryAt] = useState(0)

  // Check the initial session.
  useEffect(() => {
    checkAuth()
      .then((res) => {
        setAuthenticated(res.authenticated)
        if (res.retryAfterSeconds) setRetryAt(Date.now() + res.retryAfterSeconds * 1000)
      })
      .catch(() => setAuthenticated(false))
      .finally(() => setLoading(false))
  }, [])

  const login = useCallback(async (password: string) => {
    setLoading(true)
    setError(null)
    setRetryAt(0)
    try {
      await apiLogin(password)
      setAuthenticated(true)
    } catch (e: unknown) {
      const response = isAxiosError<{ error?: string }>(e) ? e.response : undefined
      const retryAfter = Number(response?.headers['retry-after'])
      if (Number.isInteger(retryAfter) && retryAfter > 0) {
        setRetryAt(Date.now() + retryAfter * 1000)
      } else {
        setError(response?.data?.error || 'Login failed')
      }
      throw e
    } finally {
      setLoading(false)
    }
  }, [])

  const logout = useCallback(async () => {
    await apiLogout()
    setAuthenticated(false)
  }, [])

  return { authenticated, loading, error, retryAt, login, logout }
}

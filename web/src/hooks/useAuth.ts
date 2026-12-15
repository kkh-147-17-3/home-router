import { useState, useCallback, useEffect } from 'react'
import { login as apiLogin, checkAuth, logout as apiLogout } from '../api/client'

export interface AuthState {
  authenticated: boolean
  loading: boolean
  error: string | null
  login: (password: string) => Promise<void>
  logout: () => void
}

export function useAuth(): AuthState {
  const [authenticated, setAuthenticated] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  // 초기 인증 상태 확인
  useEffect(() => {
    checkAuth()
      .then((res) => {
        setAuthenticated(res.authenticated)
      })
      .catch(() => setAuthenticated(false))
      .finally(() => setLoading(false))
  }, [])

  const login = useCallback(async (password: string) => {
    setLoading(true)
    setError(null)
    try {
      await apiLogin(password)
      setAuthenticated(true)
    } catch (e: unknown) {
      const msg =
        (e as { response?: { data?: { error?: string } } })?.response?.data?.error || 'Login failed'
      setError(msg)
      throw e
    } finally {
      setLoading(false)
    }
  }, [])

  const logout = useCallback(async () => {
    await apiLogout()
    setAuthenticated(false)
  }, [])

  return { authenticated, loading, error, login, logout }
}

import { useState, useEffect } from 'react'
import { Card, Input, Button, Alert, Typography, Spin } from 'antd'
import { LockOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { AuthState } from '../hooks/useAuth'

export default function LoginPage({ auth }: { auth: AuthState }) {
  const [password, setPassword] = useState('')
  const [remainingSeconds, setRemainingSeconds] = useState(0)
  const { retryAt } = auth
  const navigate = useNavigate()

  useEffect(() => {
    if (auth.authenticated) navigate('/dashboard', { replace: true })
  }, [auth.authenticated, navigate])

  useEffect(() => {
    const updateCountdown = () => {
      const seconds = Math.max(0, Math.ceil((retryAt - Date.now()) / 1000))
      setRemainingSeconds(seconds)
      return seconds
    }
    if (updateCountdown() === 0) return
    const timer = window.setInterval(() => {
      if (updateCountdown() === 0) window.clearInterval(timer)
    }, 1000)
    return () => window.clearInterval(timer)
  }, [retryAt])

  if (auth.loading) {
    return <div className="flex items-center justify-center min-h-screen"><Spin size="large" /></div>
  }

  const handleSubmit = async () => {
    if (retryAt > Date.now()) return
    try {
      await auth.login(password)
      navigate('/dashboard', { replace: true })
    } catch { /* error handled in auth */ }
  }

  return (
    <div className="box-border flex items-center justify-center min-h-screen p-4" lang="en">
      <Card className="w-full max-w-sm">
        <div className="text-center mb-6">
          <LockOutlined className="text-4xl text-router-accent" />
          <Typography.Title level={3} className="mt-2">Home Router</Typography.Title>
        </div>
        {auth.error && <Alert message={auth.error} type="error" className="mb-4" />}
        {remainingSeconds > 0 && (
          <Alert
            message="Too many login attempts"
            description={
              <span role="timer">
                Try again in {Math.floor(remainingSeconds / 60)}:
                {String(remainingSeconds % 60).padStart(2, '0')}.
              </span>
            }
            type="warning"
            className="mb-4"
          />
        )}
        <Input.Password
          size="large"
          placeholder="Password"
          aria-label="Password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          onPressEnter={handleSubmit}
          className="mb-4"
        />
        <Button type="primary" block size="large" disabled={remainingSeconds > 0} onClick={handleSubmit}>
          Login
        </Button>
      </Card>
    </div>
  )
}

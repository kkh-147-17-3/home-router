import { useState } from 'react'
import { Alert, Button, InputNumber, Modal, Space, Spin, Switch, Tag, App } from 'antd'
import { securityGet, securityPost } from '../../api/client'
import { usePolling } from '../../hooks/usePolling'
import { useSecurity } from './feed'

export const ruleNames: Record<string, string> = {
  login_failure: 'Repeated login failures',
  suspicious_login: 'Successful login after repeated failures',
  port_forward_change: 'New or changed port forwarding',
  port_forward_failure: 'Port forwarding failure',
  collector_failure: 'Collector outage',
  storage_failure: 'Storage failures and missing events',
  blocklist_failure: 'Blocklist update failure',
  new_device: 'New device',
  wan_concentration: 'Multiple services accessed from one source',
  dns_anomaly: 'Increase in DNS failures',
  traffic_anomaly: 'Increase in estimated outbound traffic per device',
  ddns_failure: 'DDNS update issue',
  ad_filter_disabled: 'Ad filter disabled',
}
const needs: Record<string, string> = {
  login_failure: 'Admin authentication',
  suspicious_login: 'Admin authentication',
  collector_failure: 'Collector health',
  new_device: 'DHCP leases',
  dns_anomaly: 'DNS',
  traffic_anomaly: 'WAN',
  wan_concentration: 'WAN',
  blocklist_failure: 'DNS',
  ad_filter_disabled: 'DNS',
  ddns_failure: 'DDNS',
}
type Params = { enabled: boolean; threshold: number; window: number; seconds: number }
type Rule = {
  id: string
  version: number
  effective: number
  params: Params
  lastAt: number
  falsePositives: number
  expected: number
}
const getRules = () => securityGet<{ items: Rule[]; defaults: Record<string, Params> }>('rules')
const format = (t: number) => (t ? new Date(t).toLocaleString('en-GB') : '—')
const describe = (p: Params) =>
  [
    p.enabled ? 'Enabled' : 'Disabled',
    p.threshold ? 'Threshold ' + p.threshold : '',
    p.window ? p.window + ' min' : '',
    p.seconds ? p.seconds + ' s' : '',
  ]
    .filter(Boolean)
    .join(' · ')
export function Rules() {
  const { message } = App.useApp()
  const { data, error, refresh } = usePolling(getRules, 60000)
  const [edit, setEdit] = useState<Rule>()
  const [busy, setBusy] = useState(false)
  const [params, change] = useState<Params>()
  const { health } = useSecurity()
  async function save() {
    if (!edit || !params) return
    setBusy(true)
    try {
      await securityPost('rules/' + edit.id, { ...params, version: edit.version })
      setEdit(undefined)
      message.success('New rule version applied')
    } catch {
      message.error('Check the settings and rule version.')
    } finally {
      setBusy(false)
      await refresh()
    }
  }
  if (error) return <Alert type="error" message="Could not load detection rules" />
  if (!data) return <Spin />
  return (
    <div className="router-panel soc-panel">
      <h2>Detection rules</h2>
      <p>Changes apply to new events. Existing alerts keep the rules in effect when they were created.</p>
      {data.items.map((r) => {
        const component = health?.components?.[needs[r.id]]
        return (
          <div className="soc-rule" key={r.id}>
            <div>
              <b>{ruleNames[r.id]}</b>{' '}
              <Tag color={r.params.enabled ? 'success' : 'default'}>
                {r.params.enabled ? 'Enabled' : 'Disabled'}
              </Tag>
              <small>
                {needs[r.id] || 'Router'} · {r.version > 1 ? 'Custom' : 'Default'} v{r.version} ·{' '}
                {describe(r.params)}
              </small>
              {component && (!component.enabled || !component.running) && <small>No input</small>}
              {['dns_anomaly', 'traffic_anomaly'].includes(r.id) && (
                <small>Requires at least five valid samples from the same time of day.</small>
              )}
            </div>
            <div>
              Last triggered {format(r.lastAt)}
              <small>
                Expected {r.expected} · False positives {r.falsePositives}
              </small>
            </div>
            <Button
              onClick={() => {
                setEdit(r)
                change(r.params)
              }}
            >
              Edit
            </Button>
          </div>
        )
      })}
      <Modal
        title={edit && ruleNames[edit.id]}
        open={!!edit}
        onCancel={() => setEdit(undefined)}
        onOk={save}
        confirmLoading={busy}
        okText="Apply new version"
        cancelText="Cancel"
      >
        {edit && params && (
          <Space direction="vertical">
            <div>Current · {describe(edit.params)}</div>
            <div>Default · {describe(data.defaults[edit.id])}</div>
            <label>
              Enable detection{' '}
              <Switch checked={params.enabled} onChange={(enabled) => change({ ...params, enabled })} />
            </label>
            {(['threshold', 'window', 'seconds'] as const)
              .filter((k) => edit.params[k] > 0)
              .map((k) => (
                <label key={k}>
                  {k === 'window'
                    ? 'Window (min)'
                    : k === 'seconds'
                      ? 'Duration (seconds)'
                      : edit.id === 'traffic_anomaly'
                        ? 'Minimum outbound traffic (MiB)'
                        : edit.id === 'dns_anomaly'
                          ? 'Failure rate increase (percentage points)'
                          : edit.id === 'wan_concentration'
                            ? 'Service count'
                            : 'Count'}{' '}
                  <InputNumber
                    min={1}
                    precision={0}
                    max={
                      k === 'window'
                        ? 60
                        : k === 'seconds'
                          ? 3600
                          : edit.id === 'traffic_anomaly'
                            ? 1048576
                            : 100
                    }
                    value={params[k]}
                    onChange={(v) => change({ ...params, [k]: v || 1 })}
                  />
                </label>
              ))}
            <Button onClick={() => change(data.defaults[edit.id])}>Load defaults</Button>
            <b>Proposed · {describe(params)}</b>
          </Space>
        )}
      </Modal>
    </div>
  )
}
type Session = {
  id: string
  current: boolean
  ip: string
  created: number
  active: number
  expires: number
  idle: number
}
const getSessions = () => securityGet<Session[]>('sessions')
export function Sessions() {
  const { message } = App.useApp()
  const { data, error, refresh } = usePolling(getSessions, 10000)
  const [selected, setSelected] = useState<Session>()
  const [busy, setBusy] = useState(false)
  async function revoke() {
    if (!selected) return
    setBusy(true)
    try {
      const res = await securityPost<{ revoked: boolean; current: boolean; auditAvailable: boolean }>(
        'sessions/' + selected.id + '/revoke',
        { requestId: crypto.randomUUID() }
      )
      if (!res.auditAvailable) message.warning('Check audit storage.')
      if (res.current) {
        location.assign('/login')
        return
      }
      message.info(res.revoked ? 'Session ended.' : 'Session already ended.')
      await refresh()
    } catch {
      message.error('Could not end the session.')
    } finally {
      setSelected(undefined)
      setBusy(false)
    }
  }
  if (error) return <Alert type="error" message="Could not load sessions" />
  return (
    <div className="router-panel soc-panel">
      <h2>Admin sessions</h2>
      {!data && <Spin />}
      {data?.map((s) => (
        <div className="soc-rule" key={s.id}>
          <div>
            <b>{s.ip}</b> {s.current && <Tag color="success">Current session</Tag>}
            <small>
              Reference {s.id.slice(0, 8)} · Started {format(s.created)}
            </small>
          </div>
          <div>
            Last active {format(s.active)}
            <small>
              Idle timeout {format(s.idle)} · Expires {format(s.expires)}
            </small>
          </div>
          <Button danger onClick={() => setSelected(s)}>
            End session
          </Button>
        </div>
      ))}
      <Modal
        open={!!selected}
        title="End this session?"
        okText="End"
        cancelText="Cancel"
        okButtonProps={{ danger: true }}
        onOk={revoke}
        confirmLoading={busy}
        onCancel={() => setSelected(undefined)}
      >
        {selected && (
          <p>
            {selected.ip} · {format(selected.created)}{' '}
            {selected.current && 'This will sign you out on this device.'}
          </p>
        )}
      </Modal>
    </div>
  )
}

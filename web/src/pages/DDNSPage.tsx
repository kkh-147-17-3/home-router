import { useCallback, useState } from 'react'
import { Alert, App, Card, Form, Input, Select, Switch, Button, Space, Tag, Descriptions } from 'antd'
import PageHeader from '../design-system/PageHeader'
import { ReloadOutlined, CloudSyncOutlined } from '@ant-design/icons'
import { usePolling } from '../hooks/usePolling'
import { getDDNSStatus, updateDDNS, updateDDNSConfig } from '../api/client'
import type { DDNSConfigRequest } from '../api/types'

export default function DDNSPage() {
  const { message } = App.useApp()
  const fetcher = useCallback(() => getDDNSStatus(), [])
  const { data: status, refresh, loading, error } = usePolling(fetcher, 10000)
  const [form] = Form.useForm()
  const [editing, setEditing] = useState(false)
  const [provider, setProvider] = useState('')

  const handleManualUpdate = async () => {
    try {
      await updateDDNS()
      message.success('DDNS update triggered')
      refresh()
    } catch {
      message.error('Failed to trigger DDNS update')
    }
  }

  const handleSaveConfig = async (values: DDNSConfigRequest) => {
    try {
      await updateDDNSConfig(values)
      message.success('DDNS configuration saved')
      setEditing(false)
      refresh()
    } catch {
      message.error('Failed to save DDNS configuration')
    }
  }

  const startEditing = () => {
    if (status) {
      form.setFieldsValue({
        enabled: status.enabled,
        provider: status.provider || 'cloudflare',
        domain: status.domain,
        token: '',
        zoneId: status.zoneId,
        recordId: status.recordId,
        proxied: status.proxied,
        updateUrl: '',
      })
      setProvider(status.provider || 'cloudflare')
    }
    setEditing(true)
  }

  return (
    <div className="router-page">
      <PageHeader title="DDNS">
        <Space wrap>
          <Button icon={<CloudSyncOutlined />} onClick={handleManualUpdate} disabled={!status?.enabled}>
            Manual Update
          </Button>
          <Button icon={<ReloadOutlined />} onClick={refresh}>Refresh</Button>
        </Space>
      </PageHeader>
      {error && <Alert type="error" message="DDNS status unavailable" />}
      <Card title="DDNS status" loading={loading}>
        {status && (
          <Descriptions column={1} bordered size="small">
            <Descriptions.Item label="Status">
              <Tag color={status.enabled ? 'success' : 'default'}>
                {status.enabled ? 'Enabled' : 'Disabled'}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item label="Provider">{status.provider || '-'}</Descriptions.Item>
            <Descriptions.Item label="Domain">{status.domain || '-'}</Descriptions.Item>
            <Descriptions.Item label="Current IP">{status.lastIp || '-'}</Descriptions.Item>
            <Descriptions.Item label="Last Attempt">
              {status.lastUpdate && status.lastUpdate !== '0001-01-01T00:00:00Z'
                ? new Date(status.lastUpdate).toLocaleString('en-GB')
                : '-'}
            </Descriptions.Item>
            <Descriptions.Item label="Last Success">
              {status.lastSuccessIp
                ? status.lastSuccessIp + ' · ' + new Date(status.lastSuccess!).toLocaleString('en-GB')
                : '—'}
            </Descriptions.Item>
            <Descriptions.Item label="Last Error">
              {status.lastError ? (
                <Tag color="error">{status.lastError}</Tag>
              ) : (
                <Tag color="success">None</Tag>
              )}
            </Descriptions.Item>
          </Descriptions>
        )}
      </Card>

      <Card
        title="DDNS Configuration"
        extra={
          !editing && (
            <Button type="primary" onClick={startEditing}>
              Edit
            </Button>
          )
        }
      >
        {editing ? (
          <Form
            form={form}
            layout="vertical"
            onFinish={handleSaveConfig}
            initialValues={{ enabled: false, provider: 'cloudflare', proxied: false }}
          >
            <Form.Item name="enabled" label="Enabled" valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="provider" label="Provider" rules={[{ required: true }]}>
              <Select onChange={(v) => setProvider(v)}>
                <Select.Option value="cloudflare">Cloudflare</Select.Option>
                <Select.Option value="duckdns">DuckDNS</Select.Option>
                <Select.Option value="custom">Custom</Select.Option>
              </Select>
            </Form.Item>
            <Form.Item name="domain" label="Domain" rules={[{ required: true }]}>
              <Input placeholder="example.com" />
            </Form.Item>
            <Form.Item name="token" label="API Token">
              <Input.Password placeholder="Leave empty to keep existing" />
            </Form.Item>
            {provider === 'cloudflare' && (
              <>
                <Form.Item name="zoneId" label="Zone ID">
                  <Input />
                </Form.Item>
                <Form.Item name="recordId" label="Record ID">
                  <Input />
                </Form.Item>
                <Form.Item name="proxied" label="Proxied" valuePropName="checked">
                  <Switch />
                </Form.Item>
              </>
            )}
            {provider === 'custom' && (
              <Form.Item
                name="updateUrl"
                label="Update URL"
                help="Leave blank to keep the current URL. Use {{ip}}, {{domain}}, {{token}} as placeholders"
              >
                <Input placeholder="https://provider.example/update?ip={{ip}}&domain={{domain}}" />
              </Form.Item>
            )}
            <Space>
              <Button type="primary" htmlType="submit">
                Save
              </Button>
              <Button onClick={() => setEditing(false)}>Cancel</Button>
            </Space>
          </Form>
        ) : (
          <p className="text-router-muted">Click Edit to configure DDNS settings.</p>
        )}
      </Card>
    </div>
  )
}

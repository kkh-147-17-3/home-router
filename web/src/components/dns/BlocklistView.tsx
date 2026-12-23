import { useState } from 'react'
import { Alert, Card, List, Button, Switch, Typography, App } from 'antd'
import type { DNSFilter } from '../../api/types'
import { ReloadOutlined } from '@ant-design/icons'
import { reloadBlocker, setDNSFilter } from '../../api/client'

interface Props {
  sources: string[]
  filters?: DNSFilter[]
  onRefresh: () => Promise<void>
  error: string | null
}

// Older routers may return localized names for the built-in presets.
const presets = new Map([
  ['kakao', 'KakaoTalk · Daum'],
  ['naver', 'Naver'],
  ['general', 'Web and app ads'],
])
const filterLabel = (filter: DNSFilter) => presets.get(filter.id) ?? filter.name

export default function BlocklistView({ sources, filters, onRefresh, error }: Props) {
  const { message } = App.useApp()
  const [saving, setSaving] = useState('')
  const toggle = async (filter: DNSFilter, enabled: boolean) => {
    setSaving(filter.id)
    try {
      await setDNSFilter(filter.id, enabled)
      await onRefresh()
      message.success(filterLabel(filter) + (enabled ? ' blocking enabled' : ' blocking disabled'))
    } catch {
      message.error('Could not save the filter. Check the configuration file and DNS status.')
      await onRefresh()
    } finally {
      setSaving('')
    }
  }

  const handleReload = async () => {
    try {
      await reloadBlocker()
      message.success('Blocklist reload started')
    } catch {
      message.error('Failed to reload blocklist')
    }
  }

  return (
    <div className="router-stack">
      <Card title="Ad blocking by service">
        <Typography.Paragraph type="secondary">
          Filters apply to devices that use this router for DNS. Ads served from the same domain as the content,
          such as YouTube video ads and some in-app banners, may still appear.
        </Typography.Paragraph>
        {error ? (
          <Alert type="error" message="Could not load filter status." />
        ) : (
          <List
            loading={!filters}
            dataSource={filters}
            renderItem={(filter) => (
              <List.Item
                key={filter.id}
                extra={
                  <Switch
                    aria-label={filterLabel(filter)}
                    checked={filter.enabled}
                    checkedChildren="On"
                    unCheckedChildren="Off"
                    loading={saving === filter.id}
                    disabled={!!saving}
                    onChange={(enabled) => toggle(filter, enabled)}
                  />
                }
              >
                <List.Item.Meta
                  title={filterLabel(filter)}
                  description={
                    <details>
                      <summary style={{ cursor: 'pointer' }}>{filter.domains.length} {filter.domains.length === 1 ? 'domain' : 'domains'}</summary>
                      {filter.domains.map((domain) => (
                        <div key={domain} style={{ overflowWrap: 'anywhere' }}>
                          {domain}
                        </div>
                      ))}
                    </details>
                  }
                />
              </List.Item>
            )}
          />
        )}
        <Typography.Text type="secondary">
          Another filter may still block the same domain. Add it to the whitelist to allow it.
        </Typography.Text>
      </Card>
      <Card
        title="Blocklist Sources"
        extra={
          <Button icon={<ReloadOutlined />} onClick={handleReload}>
            Reload
          </Button>
        }
      >
        <List
          dataSource={sources}
          renderItem={(item) => (
            <List.Item>
              <code className="text-sm break-all">{item}</code>
            </List.Item>
          )}
          locale={{ emptyText: 'No blocklist sources configured' }}
        />
      </Card>
    </div>
  )
}

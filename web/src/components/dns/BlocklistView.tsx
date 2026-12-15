import { useState } from 'react'
import { Alert, Card, List, Button, Switch, Typography, message } from 'antd'
import type { DNSFilter } from '../../api/types'
import { ReloadOutlined } from '@ant-design/icons'
import { reloadBlocker, setDNSFilter } from '../../api/client'

interface Props {
  sources: string[]
  filters?: DNSFilter[]
  onRefresh: () => Promise<void>
  error: string | null
}

export default function BlocklistView({ sources, filters, onRefresh, error }: Props) {
  const [saving, setSaving] = useState('')
  const toggle = async (filter: DNSFilter, enabled: boolean) => {
    setSaving(filter.id)
    try {
      await setDNSFilter(filter.id, enabled)
      await onRefresh()
      message.success(filter.name + (enabled ? ' 차단 켜짐' : ' 차단 꺼짐'))
    } catch {
      message.error('차단 설정을 저장하지 못했습니다. 설정 파일과 DNS 상태를 확인하세요.')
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
    <div className="space-y-4">
      <Card title="서비스별 광고 차단">
        <Typography.Paragraph type="secondary">
          이 공유기의 DNS를 쓰는 기기에 적용됩니다. 같은 주소에서 제공되는 유튜브 영상 광고나 앱 안의
          기본 배너는 남을 수 있습니다.
        </Typography.Paragraph>
        {error ? (
          <Alert type="error" message="필터 상태를 가져오지 못했습니다." />
        ) : (
          <List
            loading={!filters}
            dataSource={filters}
            renderItem={(filter) => (
              <List.Item
                key={filter.id}
                extra={
                  <Switch
                    aria-label={filter.name}
                    checked={filter.enabled}
                    checkedChildren="켬"
                    unCheckedChildren="끔"
                    loading={saving === filter.id}
                    disabled={!!saving}
                    onChange={(enabled) => toggle(filter, enabled)}
                  />
                }
              >
                <List.Item.Meta
                  title={filter.name}
                  description={
                    <details>
                      <summary style={{ cursor: 'pointer' }}>도메인 {filter.domains.length}개</summary>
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
          여러 목록에 포함된 주소는 필터 하나를 꺼도 차단될 수 있습니다. 예외는 Whitelist에 등록하세요.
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

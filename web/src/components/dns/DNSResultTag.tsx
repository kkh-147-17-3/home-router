import { Tag } from 'antd'
import type { QueryEntry } from '../../api/types'

const reasons: Record<string, string> = {
  kakao: '카카오 · 다음',
  naver: '네이버',
  general: '일반 광고',
  custom: '외부 목록',
}

export default function DNSResultTag({ entry }: { entry: QueryEntry }) {
  if (entry.blocked) {
    const reason = reasons[entry.blockReason || '']
    return <Tag color="red">{reason ? '차단 · ' + reason : 'Blocked'}</Tag>
  }
  if (entry.stale) return <Tag color="orange">Stale</Tag>
  if (entry.rcode && entry.rcode !== 'NOERROR') return <Tag>{entry.rcode}</Tag>
  if (entry.cached) return <Tag color="blue">Cached</Tag>
  return <Tag color="green">Allowed</Tag>
}

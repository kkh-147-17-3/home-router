import { Tag } from 'antd'
import type { QueryEntry } from '../../api/types'

const reasons: Record<string, string> = {
  kakao: 'KakaoTalk · Daum',
  naver: 'Naver',
  general: 'General ads',
  custom: 'External list',
}

export default function DNSResultTag({ entry }: { entry: QueryEntry }) {
  if (entry.blocked) {
    const reason = reasons[entry.blockReason || '']
    return <Tag color="error">{reason ? 'Blocked · ' + reason : 'Blocked'}</Tag>
  }
  if (entry.stale) return <Tag color="warning">Stale</Tag>
  if (entry.rcode && entry.rcode !== 'NOERROR') return <Tag>{entry.rcode}</Tag>
  if (entry.cached) return <Tag color="processing">Cached</Tag>
  return <Tag color="success">Allowed</Tag>
}

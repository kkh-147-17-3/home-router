import { Tag } from 'antd'
import type { AccessEntry } from '../../api/types'

const verdicts = {
  ACCEPT: { label: '허용', color: 'green' },
  DROP: { label: '차단', color: 'red' },
  REJECT: { label: '거부', color: 'orange' },
  UNKNOWN: { label: '판정 미확인', color: 'default' },
}

export default function FirewallVerdict({ entry, korean = false }: { entry: AccessEntry; korean?: boolean }) {
  const { action, kind, verdictSource } = entry
  // Older observations could have a hard-coded action without any firewall evidence.
  const key = kind === 'wan' && verdictSource === 'nftrace' &&
    (action === 'ACCEPT' || action === 'DROP' || action === 'REJECT') ? action : 'UNKNOWN'
  const verdict = verdicts[key]
  return (
    <span>
      <Tag color={verdict.color}>{korean ? verdict.label : key}</Tag>
    </span>
  )
}

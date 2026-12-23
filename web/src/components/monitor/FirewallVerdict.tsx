import { Tag } from 'antd'
import type { AccessEntry } from '../../api/types'

const verdicts = {
  ACCEPT: { label: 'Allowed', color: 'success' },
  DROP: { label: 'Dropped', color: 'error' },
  REJECT: { label: 'Rejected', color: 'warning' },
  UNKNOWN: { label: 'Unknown', color: 'default' },
}

export function ConnectionResult({ entry }: { entry: AccessEntry }) {
  if (entry.kind !== 'wan' || entry.protocol !== 'tcp' ||
    (entry.verdictSource === 'nftrace' && ['DROP', 'REJECT'].includes(entry.action))) {
    return <span aria-label="Not applicable">—</span>
  }
  const { sshAuthenticatedAt, tcpConfirmedAt } = entry
  const at = sshAuthenticatedAt || tcpConfirmedAt
  if (!at) return <span className="text-router-muted">Unconfirmed</span>
  const time = new Date(at)
  return (
    <span>
      <Tag color={sshAuthenticatedAt ? 'success' : 'processing'}>
        {sshAuthenticatedAt ? 'SSH authenticated' : 'TCP connected'}
      </Tag>
      <time dateTime={at} title={time.toLocaleString('en-GB')}>{time.toLocaleTimeString('en-GB')}</time>
    </span>
  )
}

export default function FirewallVerdict({ entry }: { entry: AccessEntry }) {
  const { action, kind, verdictSource } = entry
  // Older observations could have a hard-coded action without any firewall evidence.
  const key = kind === 'wan' && verdictSource === 'nftrace' &&
    (action === 'ACCEPT' || action === 'DROP' || action === 'REJECT') ? action : 'UNKNOWN'
  const verdict = verdicts[key]
  return (
    <span>
      <Tag color={verdict.color}>{verdict.label}</Tag>
    </span>
  )
}

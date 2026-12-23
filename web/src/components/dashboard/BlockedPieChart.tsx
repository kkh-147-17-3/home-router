interface Props {
  total: number
  blocked: number
}

export default function BlockedPieChart({ total, blocked }: Props) {
  const allowed = total - blocked
  const allowedShare = total ? (allowed / total) * 100 : 0
  const groups = [
    { name: 'Allowed', count: allowed, share: allowedShare },
    { name: 'Blocked', count: blocked, share: 100 - allowedShare },
  ]

  return (
    <section className="router-panel dashboard-panel query-outcomes">
      <h2 className="router-heading">Query outcomes</h2>
      <div className="outcome-ring">
        <svg aria-hidden="true" viewBox="0 0 160 160" fill="none" strokeWidth="14">
          <circle cx="80" cy="80" r="72" stroke={total ? 'var(--blocked)' : 'var(--router-line)'} />
          <circle cx="80" cy="80" r="72" stroke="var(--allowed)" transform="rotate(-90 80 80)"
            pathLength="100" strokeDasharray={`${allowedShare} 100`} />
        </svg>
        <strong>{total.toLocaleString('en-US')}</strong>
        <span>Queries</span>
      </div>
      <dl>
        {groups.map(({ name, count, share }) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>{count.toLocaleString('en-US')}</dd>
            <dd>{total ? `${share.toFixed(1)}%` : '—'}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

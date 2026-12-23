import type { TopEntry } from '../../api/types'

interface Props {
  kind: 'domains' | 'clients'
  data: TopEntry[]
}

export default function QueryRanking({ kind, data }: Props) {
  const domains = kind === 'domains'
  const max = data[0]?.count || 1

  return (
    <section className="router-panel dashboard-panel query-ranking">
      <header className="panel-header">
        <h2 className="router-heading">{domains ? 'Top blocked domains' : 'Top clients'}</h2>
        <span>{domains ? 'Blocks' : 'Queries'}</span>
      </header>
      {data.length === 0 ? (
        <p className="dashboard-message">{domains ? 'No blocked domains' : 'No DNS clients recorded'}</p>
      ) : (
        <ol>
          {data.map(({ name, label, count }, index) => (
            <li key={name}>
              <span className="query-rank" aria-hidden="true">{index + 1}</span>
              <span className="query-name">
                {label || name}
                {label && <span className="query-address">{name}</span>}
              </span>
              <span className="query-bar" aria-hidden="true">
                <span style={{ width: `${(count / max) * 100}%` }} />
              </span>
              <span className="query-count">{count.toLocaleString('en-US')}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}

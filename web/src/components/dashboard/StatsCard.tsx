interface Props {
  title: string
  value: string | number
}

export default function StatsCard({ title, value }: Props) {
  return (
    <div>
      <dt>{title}</dt>
      <dd>{typeof value === 'number' ? value.toLocaleString('en-US') : value}</dd>
    </div>
  )
}

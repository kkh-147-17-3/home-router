import type { ReactNode } from 'react'

export default function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <header className="router-page-header">
      <h1 className="router-title">{title}</h1>
      {children}
    </header>
  )
}

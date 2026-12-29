import type { ReactNode } from 'react'

export function KeyFact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="keys-facts__row">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

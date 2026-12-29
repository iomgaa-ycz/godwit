import type { ReactNode } from 'react'

/** One line of the facts of a key, inside `<dl className="keys-facts">`. */
export function KeyFact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="keys-facts__row">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

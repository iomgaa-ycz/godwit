import type { ReactNode } from 'react'
import { SlotFeet, type MetricSlotItem } from '../../runtime'

interface Lone {
  project: string
  stats: undefined
}

export function LoneMetrics({ items, project, className, children }: { items: readonly MetricSlotItem<Lone>[]; project: string; className: string; children: ReactNode }) {
  if (items.length === 0) return null
  return (
    <section className="lone-metrics">
      <div className={className}>{children}</div>
      <SlotFeet items={items} props={{ project, stats: undefined }} />
    </section>
  )
}

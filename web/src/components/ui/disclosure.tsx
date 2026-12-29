import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'

export function Disclosure({
  summary,
  count,
  hint,
  defaultOpen,
  children,
  className,
}: {
  summary: ReactNode
  count?: ReactNode
  hint?: ReactNode
  defaultOpen?: boolean
  children: ReactNode
  className?: string
}) {
  return (
    <details className={['disclosure', className ?? ''].filter(Boolean).join(' ')} open={defaultOpen}>
      <summary>
        <ChevronRight size={14} strokeWidth={2} className="disclosure__chev" aria-hidden="true" />
        <span className="disclosure__label">{summary}</span>
        {count != null ? <span className="disclosure__count">{count}</span> : null}
        {hint ? <span className="disclosure__hint">{hint}</span> : null}
      </summary>
      <div className="disclosure__body">{children}</div>
    </details>
  )
}

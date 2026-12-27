import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'

/**
 * Secondary content collapsed by default: native <details>, the summary
 * names the group and shows its count, so nothing is hidden without a trace.
 * Use for explanations, reference tables, raw config, request headers/body
 * and "the rest" of a list once its exceptions are shown.
 */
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

import { ChevronDown, ChevronUp } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './button'

/** The last line of a panel that keeps some of its rows folded away: a button over the whole width that shows them, and folds them again. */
export function FoldRow({ open, onToggle, children }: { open: boolean; onToggle: () => void; children: ReactNode }) {
  return (
    <button type="button" className="fold-row" aria-expanded={open} onClick={onToggle}>
      <ChevronDown size={14} strokeWidth={2} className="fold-row__chev" aria-hidden="true" />
      {children}
    </button>
  )
}

/** In the head of a panel that folds to that one line (`is-collapsed`): 收起, 展开. */
export function FoldButton({ open, onToggle }: { open: boolean; onToggle: () => void }) {
  const { t } = useTranslation()
  const Icon = open ? ChevronUp : ChevronDown
  return (
    <Button variant="tertiary" size="xs" onClick={onToggle} aria-expanded={open}>
      <Icon size={14} strokeWidth={2} aria-hidden="true" />
      {t(open ? 'common.fold' : 'common.unfold')}
    </Button>
  )
}

import { CircleAlert, Info, TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'

export type NoteTone = 'default' | 'warning' | 'error'

const ICON = { default: Info, warning: TriangleAlert, error: CircleAlert }

/** Geist Note: an inline banner with an icon, optional action on the right. */
export function Note({
  tone = 'default',
  filled = false,
  size = 'md',
  action,
  children,
}: {
  tone?: NoteTone
  filled?: boolean
  size?: 'sm' | 'md'
  action?: ReactNode
  children: ReactNode
}) {
  const Icon = ICON[tone]
  const cls = ['note', `note--${tone}`, filled ? 'note--filled' : '', size === 'sm' ? 'note--sm' : ''].filter(Boolean).join(' ')
  return (
    <div className={cls} role={tone === 'error' || tone === 'warning' ? 'alert' : 'note'}>
      <Icon size={16} strokeWidth={2} aria-hidden="true" />
      <div className="note__body">{children}</div>
      {action ? <div className="note__action">{action}</div> : null}
    </div>
  )
}

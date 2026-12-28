import { cva } from 'class-variance-authority'
import { CircleAlert, Info, TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import { cn } from '../../lib/cn'

export type NoteTone = 'default' | 'warning' | 'error'

const ICON = { default: Info, warning: TriangleAlert, error: CircleAlert }

const noteVariants = cva('note', {
  variants: {
    tone: {
      default: 'note--default',
      warning: 'note--warning',
      error: 'note--error',
    },
    filled: {
      true: 'note--filled',
      false: '',
    },
    size: {
      sm: 'note--sm',
      md: '',
    },
  },
  defaultVariants: {
    tone: 'default',
    filled: false,
    size: 'md',
  },
})

export function Note({
  tone = 'default',
  filled = false,
  size = 'md',
  action,
  className,
  children,
}: {
  tone?: NoteTone
  filled?: boolean
  size?: 'sm' | 'md'
  action?: ReactNode
  className?: string
  children: ReactNode
}) {
  const Icon = ICON[tone]
  return (
    <div className={cn(noteVariants({ tone, filled, size }), className)} role={tone === 'error' || tone === 'warning' ? 'alert' : 'note'}>
      <Icon size={16} strokeWidth={2} aria-hidden="true" />
      <div className="note__body">{children}</div>
      {action ? <div className="note__action">{action}</div> : null}
    </div>
  )
}

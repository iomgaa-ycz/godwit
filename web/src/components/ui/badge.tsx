import { cva } from 'class-variance-authority'
import { forwardRef, type HTMLAttributes, type ReactNode } from 'react'
import { cn } from '../../lib/cn'

export type BadgeTone = 'gray' | 'green' | 'blue' | 'amber' | 'red' | 'teal' | 'purple' | 'pink'

const badgeVariants = cva('badge', {
  variants: {
    tone: {
      gray: 'badge--gray',
      green: 'badge--green',
      blue: 'badge--blue',
      amber: 'badge--amber',
      red: 'badge--red',
      teal: 'badge--teal',
      purple: 'badge--purple',
      pink: 'badge--pink',
    },
    size: {
      sm: '',
      md: 'badge--md',
    },
    solid: {
      true: 'badge--solid',
      false: '',
    },
  },
  defaultVariants: {
    tone: 'gray',
    size: 'sm',
    solid: false,
  },
})

export const Badge = forwardRef<
  HTMLSpanElement,
  { tone?: BadgeTone; size?: 'sm' | 'md'; solid?: boolean; icon?: ReactNode; children: ReactNode } & HTMLAttributes<HTMLSpanElement>
>(function Badge({ tone = 'gray', size = 'sm', solid = false, icon, children, className, ...rest }, ref) {
  return (
    <span ref={ref} className={cn(badgeVariants({ tone, size, solid }), className)} {...rest}>
      {icon}
      {children}
    </span>
  )
})

export const Chip = forwardRef<HTMLSpanElement, HTMLAttributes<HTMLSpanElement> & { mono?: boolean }>(function Chip(
  { mono = true, className, ...rest },
  ref,
) {
  return <span ref={ref} className={cn('chip', mono ? 'mono' : '', className)} {...rest} />
})

export function StatusDot({ tone, size = 'md', label }: { tone: 'warn' | 'bad' | 'idle' | 'neutral'; size?: 'sm' | 'md'; label?: string }) {
  return (
    <span
      className={cn('dot', `dot--${tone}`, size === 'sm' ? 'dot--sm' : '')}
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    />
  )
}

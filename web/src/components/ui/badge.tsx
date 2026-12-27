import { forwardRef, type HTMLAttributes, type ReactNode } from 'react'

export type BadgeTone = 'gray' | 'green' | 'blue' | 'amber' | 'red' | 'teal' | 'purple' | 'pink'

/**
 * Geist Badge: a pill label. Subtle (tinted) by default, `solid` for the
 * filled look. sm = 20px / 11px (default), md = 24px / 12px.
 */
export const Badge = forwardRef<HTMLSpanElement, { tone?: BadgeTone; size?: 'sm' | 'md'; solid?: boolean; icon?: ReactNode; children: ReactNode } & HTMLAttributes<HTMLSpanElement>>(function Badge(
  { tone = 'gray', size = 'sm', solid = false, icon, children, className, ...rest },
  ref,
) {
  const cls = ['badge', `badge--${tone}`, size === 'md' ? 'badge--md' : '', solid ? 'badge--solid' : '', className ?? ''].filter(Boolean).join(' ')
  return (
    <span ref={ref} className={cls} {...rest}>
      {icon}
      {children}
    </span>
  )
})

/**
 * Geist StatusDot: 10px (or 8px) circle in the deployment-status colours.
 * `neutral` is the gray dot of a healthy gateway; `idle` the
 * near-background gray of "nothing there yet".
 */
export function StatusDot({ tone, size = 'md', label }: { tone: 'warn' | 'bad' | 'idle' | 'neutral'; size?: 'sm' | 'md'; label?: string }) {
  return (
    <span
      className={['dot', `dot--${tone}`, size === 'sm' ? 'dot--sm' : ''].filter(Boolean).join(' ')}
      role={label ? 'img' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
    />
  )
}

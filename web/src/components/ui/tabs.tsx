import * as T from '@radix-ui/react-tabs'
import type { MouseEvent, ReactNode } from 'react'

const QUIET = { preventScroll: true, focusVisible: false }

const focusQuietly = (e: MouseEvent<HTMLButtonElement>): void => {
  if (e.button === 0 && !e.ctrlKey) e.currentTarget.focus(QUIET)
}

export function Tabs<V extends string>({
  value,
  onChange,
  items,
  label,
  variant = 'primary',
  children,
}: {
  value: V
  onChange: (v: V) => void
  items: { value: V; label: ReactNode; disabled?: boolean }[]
  label: string
  variant?: 'primary' | 'secondary'
  children?: ReactNode
}) {
  return (
    <T.Root value={value} onValueChange={(v) => onChange(v as V)}>
      <T.List className={variant === 'secondary' ? 'gtabs gtabs--secondary' : 'gtabs'} aria-label={label}>
        {items.map((it) => (
          <T.Trigger key={it.value} value={it.value} className="gtab" disabled={it.disabled} onMouseDown={focusQuietly}>
            {it.label}
          </T.Trigger>
        ))}
      </T.List>
      {children}
    </T.Root>
  )
}

export const TabsContent = T.Content

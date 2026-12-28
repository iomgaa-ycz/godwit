import * as M from '@radix-ui/react-dropdown-menu'
import { Check, ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { isCommandOverlayActive } from './overlay'

export const Menu = M.Root
export const MenuTrigger = M.Trigger

export function MenuContent({
  children,
  align = 'end',
  side = 'bottom',
  yieldFocus,
}: {
  children: ReactNode
  align?: 'start' | 'end' | 'center'
  side?: 'top' | 'right' | 'bottom' | 'left'
  /** True when a row opened a panel that has taken focus: the closing menu then leaves it there. */
  yieldFocus?: () => boolean
}) {
  return (
    <M.Portal>
      <M.Content
        className="menu"
        align={align}
        side={side}
        sideOffset={6}
        collisionPadding={8}
        onCloseAutoFocus={(e) => {
          if (isCommandOverlayActive() || yieldFocus?.()) e.preventDefault()
        }}
      >
        {children}
      </M.Content>
    </M.Portal>
  )
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <M.Label className="menu__label">{children}</M.Label>
}

export const MenuSeparator = () => <M.Separator className="menu__sep" />

/** One choice among the rows; null: none of them is chosen. */
export function MenuRadioGroup<T extends string>({ value, onChange, children }: { value: T | null; onChange: (v: T) => void; children: ReactNode }) {
  return (
    <M.RadioGroup value={value ?? undefined} onValueChange={(v) => onChange(v as T)}>
      {children}
    </M.RadioGroup>
  )
}

export function MenuItem({ children, onSelect, danger, disabled }: { children: ReactNode; onSelect?: () => void; danger?: boolean; disabled?: boolean }) {
  return (
    <M.Item className={danger ? 'menu__item menu__item--danger' : 'menu__item'} onSelect={onSelect} disabled={disabled}>
      {children}
    </M.Item>
  )
}

export function MenuRadioItem({ value, children }: { value: string; children: ReactNode }) {
  return (
    <M.RadioItem className="menu__item" value={value}>
      <span className="menu__check">
        <M.ItemIndicator>
          <Check size={16} strokeWidth={2} />
        </M.ItemIndicator>
      </span>
      {children}
    </M.RadioItem>
  )
}

export const MenuSub = M.Sub

/** A row that opens a submenu (the draft-field panel of a data badge, the nav's "更多"). */
export function MenuSubTrigger({ children }: { children: ReactNode }) {
  return (
    <M.SubTrigger className="menu__item menu__item--sub">
      {children}
      <ChevronRight size={16} strokeWidth={2} className="menu__chev" aria-hidden="true" />
    </M.SubTrigger>
  )
}

export function MenuSubContent({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <M.Portal>
      <M.SubContent className={['menu', className ?? ''].filter(Boolean).join(' ')} sideOffset={6} collisionPadding={8}>
        {children}
      </M.SubContent>
    </M.Portal>
  )
}

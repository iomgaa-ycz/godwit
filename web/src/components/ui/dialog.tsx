import * as D from '@radix-ui/react-dialog'
import type { ReactNode } from 'react'

/**
 * Geist Modal on Radix Dialog: 540px, radius 12, modal shadow, 20px body,
 * heading-20 title, actions row (cancel left, confirm right; one button alone
 * stands right).
 */
export function Dialog({
  open,
  onOpenChange,
  title,
  description,
  actions,
  children,
  width,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
  children?: ReactNode
  width?: number
}) {
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="dialog-overlay" />
        <D.Content className="dialog" style={width ? { width: `min(${width}px, calc(100vw - 32px))` } : undefined}>
          <div className="dialog__body">
            <D.Title className="dialog__title">{title}</D.Title>
            {description ? <D.Description className="dialog__sub">{description}</D.Description> : <D.Description className="sr-only">{title}</D.Description>}
            {children}
          </div>
          {actions ? <div className="dialog__actions">{actions}</div> : null}
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}

export const DialogClose = D.Close

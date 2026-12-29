import * as D from '@radix-ui/react-dialog'
import { useRef, type ReactNode } from 'react'
import { Button } from './button'
import { useReturnFocus, type FocusableElement } from './overlay'

export { useReturnFocus, type FocusableElement }

export function Dialog({
  open,
  onOpenChange,
  title,
  description,
  actions,
  children,
  width,
  persistent = false,
  returnFocus,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  title: ReactNode
  description?: ReactNode
  actions?: ReactNode
  children?: ReactNode
  width?: number
  /** A press beside it does not close it: for what is shown only once. */
  persistent?: boolean
  returnFocus?: () => HTMLElement | null
}) {
  const onCloseAutoFocus = useReturnFocus(open, returnFocus)
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="dialog-overlay" />
        <D.Content className="dialog" style={width ? { width: `min(${width}px, calc(100vw - 32px))` } : undefined} onCloseAutoFocus={onCloseAutoFocus} onInteractOutside={persistent ? (e) => e.preventDefault() : undefined}>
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

export function AlertDialog({
  open,
  onOpenChange,
  title,
  description,
  cancelLabel,
  confirmLabel,
  onConfirm,
  pending = false,
  children,
  returnFocus,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  title: ReactNode
  description?: ReactNode
  cancelLabel: string
  confirmLabel: string
  onConfirm: () => void
  pending?: boolean
  children?: ReactNode
  returnFocus?: () => HTMLElement | null
}) {
  const onCloseAutoFocus = useReturnFocus(open, returnFocus)
  const content = useRef<HTMLDivElement>(null)
  /** The confirm button goes dead under the press, and a dead button holds no focus: the dialog keeps it until the answer. */
  const confirm = () => {
    content.current?.focus({ preventScroll: true })
    onConfirm()
  }
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <D.Portal>
        <D.Overlay className="dialog-overlay" />
        <D.Content
          ref={content}
          role="alertdialog"
          className="dialog"
          style={{ width: 'min(440px, calc(100vw - 32px))' }}
          onCloseAutoFocus={onCloseAutoFocus}
          onPointerDownOutside={(e) => e.preventDefault()}
          onInteractOutside={(e) => e.preventDefault()}
        >
          <div className="dialog__body">
            <D.Title className="dialog__title">{title}</D.Title>
            {description ? <D.Description className="dialog__sub">{description}</D.Description> : <D.Description className="sr-only">{title}</D.Description>}
            {children}
          </div>
          <div className="dialog__actions">
            <Button variant="secondary" size="sm" onClick={() => onOpenChange(false)}>
              {cancelLabel}
            </Button>
            <Button variant="danger" size="sm" disabled={pending} onClick={confirm}>
              {confirmLabel}
            </Button>
          </div>
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}

export const DialogClose = D.Close

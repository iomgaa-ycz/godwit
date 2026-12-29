import * as D from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { forwardRef, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './button'
import { isInsideCommandOverlay, type FocusableElement } from './overlay'
import { Tooltip } from './tooltip'

export const Sheet = forwardRef<
  HTMLDivElement,
  {
    open: boolean
    onOpenChange: (open: boolean) => void
    title: ReactNode
    description?: ReactNode
    className?: string
    keepOpenOn?: (target: Element) => boolean
    returnFocus?: () => FocusableElement | null
    showClose?: boolean
    footer?: ReactNode
    children: ReactNode
  }
>(function Sheet({ open, onOpenChange, title, description, className, keepOpenOn, returnFocus, showClose = true, footer, children }, ref) {
  const { t } = useTranslation()
  const press = useRef(false)
  const byPress = useRef(false)
  return (
    <D.Root
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          byPress.current = press.current
          press.current = false
        }
        onOpenChange(next)
      }}
      modal={false}
    >
      <D.Content
        ref={ref}
        className={className}
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          ;(e.currentTarget as HTMLElement).focus({ preventScroll: true })
        }}
        onFocusOutside={(e) => e.preventDefault()}
        onFocus={() => {
          press.current = false
          byPress.current = false
        }}
        onPointerDownOutside={(e) => {
          if (e.target instanceof Element && (isInsideCommandOverlay(e.target) || keepOpenOn?.(e.target))) e.preventDefault()
          else press.current = true
        }}
        onCloseAutoFocus={(e) => {
          e.preventDefault()
          const at = document.activeElement
          const lost = at === null || at === document.body || at === document.documentElement
          if (!byPress.current && lost) returnFocus?.()?.focus({ preventScroll: true })
          byPress.current = false
        }}
      >
        <header className="sheet__head">
          <div className="sheet__titles">
            <D.Title asChild>
              <h3 className="sheet__title">{title}</h3>
            </D.Title>
            {description ? (
              <D.Description asChild>
                <p className="sheet__sub">{description}</p>
              </D.Description>
            ) : null}
          </div>
          {showClose ? (
            <Tooltip content={t('common.close')}>
              <D.Close asChild>
                <Button variant="tertiary" size="sm" icon aria-label={t('common.close')}>
                  <X size={16} strokeWidth={2} aria-hidden="true" />
                </Button>
              </D.Close>
            </Tooltip>
          ) : null}
        </header>
        {children}
        {footer ? <footer className="sheet__foot">{footer}</footer> : null}
      </D.Content>
    </D.Root>
  )
})

export function SheetSection({ title, aside, children }: { title: ReactNode; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="sheet__section">
      <div className="sheet__section-head">
        <h3 className="sheet__section-title">{title}</h3>
        {aside ? <span className="sheet__section-aside">{aside}</span> : null}
      </div>
      {children}
    </section>
  )
}

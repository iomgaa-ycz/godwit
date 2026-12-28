import * as D from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { forwardRef, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './button'
import { isInsideCommandOverlay, type FocusableElement } from './overlay'
import { Tooltip } from './tooltip'

/**
 * A side panel on Radix Dialog, non-modal and rendered in place (no Portal, no
 * overlay): the page behind it stays readable and clickable, and the panel
 * keeps its place in the page layout (beside a list on a wide screen).
 *
 * The page decides when it is open and what it shows; the panel only reports
 * `onOpenChange(false)` and the caller must then close or unmount it.
 * - `keepOpenOn(target)`: a press outside that lands on `target` does not
 *   close the panel (the list that picks what the panel shows).
 * - `returnFocus()`: where focus goes after Esc, the close button or the
 *   caller closing it, when focus was lost with the panel; focus that sits on
 *   another element stays there, and after a press outside that closed the
 *   panel focus stays where the user pressed. A press outside the caller
 *   refused counts no more once focus is back in the panel.
 *
 * A panel driven by the address must put every link (`a[href]`) in
 * `keepOpenOn`: Radix decides a primary-button outside press on the click,
 * which runs after the link's own handler, so closing by another address
 * change would overwrite the link's navigation. Every outside entry that can
 * change what the panel shows belongs in `keepOpenOn`. The content of a
 * popover (in a Portal) counts as outside too: its entry is either a link, or
 * the `.pop` and its trigger are listed.
 *
 * Not for use inside a modal dialog: the panel is a page-level piece.
 */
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

/** A titled group inside the plugin drawer: heading-14 L1 label, then its content (no box). */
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

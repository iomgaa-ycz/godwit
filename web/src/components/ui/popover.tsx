import * as P from '@radix-ui/react-popover'
import type { ReactNode } from 'react'
import { isCommandOverlayActive } from './overlay'

/**
 * A click popover on Radix Popover (Geist look: surface, radius 12, menu
 * shadow): the trigger is a plain inline button that keeps its text's ink;
 * the panel opens under it (above when there is no room), closes on Esc
 * (focus back on the trigger), an outside click, or the trigger again. Used
 * by the filter bar's "more filters"; not for menus (use `Menu`) and not for
 * hints (use `Tooltip`).
 */
export function Popover({
  children,
  content,
  label,
  width = 320,
  triggerClassName,
  triggerLabel,
}: {
  /** What the trigger shows. */
  children: ReactNode
  /** The panel; rendered only while open. */
  content: ReactNode
  /** Accessible name of the panel. */
  label: string
  /** Width of the panel in pixels; it is never wider than the screen less 16px. */
  width?: number
  triggerClassName?: string
  /** Accessible name of the trigger when its text is not enough. */
  triggerLabel?: string
}) {
  return (
    <P.Root>
      <P.Trigger className={['pop-trigger', triggerClassName ?? ''].filter(Boolean).join(' ')} aria-label={triggerLabel}>
        {children}
      </P.Trigger>
      <P.Portal>
        <P.Content
          className="pop"
          aria-label={label}
          side="bottom"
          align="start"
          sideOffset={6}
          collisionPadding={8}
          style={{ width, maxWidth: 'calc(100vw - 16px)' }}
          onCloseAutoFocus={(e) => {
            if (isCommandOverlayActive()) e.preventDefault()
          }}
        >
          {content}
        </P.Content>
      </P.Portal>
    </P.Root>
  )
}

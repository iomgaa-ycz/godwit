import * as P from '@radix-ui/react-popover'
import type { ReactNode } from 'react'
import { isCommandOverlayActive } from './overlay'

export function Popover({
  children,
  content,
  label,
  width = 320,
  triggerClassName,
  triggerLabel,
}: {
  children: ReactNode
  content: ReactNode
  label: string
  width?: number
  triggerClassName?: string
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

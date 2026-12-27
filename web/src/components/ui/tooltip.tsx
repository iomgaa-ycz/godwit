import * as T from '@radix-ui/react-tooltip'
import type { ReactNode } from 'react'

export const TooltipProvider = T.Provider

/**
 * Geist Tooltip: inverted ink, 13px, 6px 8px padding, radius 6, no arrow.
 * `delay` overrides the provider's open delay (NumLink waits 400 ms). `card`
 * is the popover look (surface, menu shadow, radius 12) for a hint that is a
 * small table: the numbers behind one bar of a chart.
 */
export function Tooltip({ content, children, side = 'top', delay, card = false }: { content: ReactNode; children: ReactNode; side?: 'top' | 'bottom' | 'left' | 'right'; delay?: number; card?: boolean }) {
  return (
    <T.Root delayDuration={delay}>
      <T.Trigger asChild>{children}</T.Trigger>
      <T.Portal>
        <T.Content className={card ? 'tip tip--card' : 'tip'} side={side} sideOffset={6} collisionPadding={8}>
          {content}
        </T.Content>
      </T.Portal>
    </T.Root>
  )
}

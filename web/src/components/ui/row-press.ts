import type { MouseEvent } from 'react'

/** Whether a panel that a press opened (a held `Peek`, a `Popover`) is on the page. */
const panelOpen = () => document.querySelector('[data-radix-popper-content-wrapper] [role="dialog"]') !== null

/** Whether the press now under way started beside an open panel. */
let beside = false

/**
 * The handlers of a row that opens on a press anywhere in it. A link, a button
 * or a field of its own acts for itself, selecting text opens nothing, and
 * neither does what hangs from the row but lies elsewhere on the page. A press
 * beside an open panel only closes the panel.
 */
export function rowPress(open: (e: MouseEvent<HTMLElement>) => void) {
  return {
    onPointerDownCapture: () => {
      beside = panelOpen()
    },
    onClick: (e: MouseEvent<HTMLElement>) => {
      const closes = beside
      beside = false
      const on = e.target as HTMLElement
      if (closes || !e.currentTarget.contains(on) || on.closest('a, button, input, select, [role="button"]') || window.getSelection()?.toString()) return
      open(e)
    },
  }
}

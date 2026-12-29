import type { MouseEvent } from 'react'

const panelOpen = () => document.querySelector('[data-radix-popper-content-wrapper] [role="dialog"]') !== null

let beside = false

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

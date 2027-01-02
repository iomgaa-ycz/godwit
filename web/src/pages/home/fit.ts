import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react'
import { useMedia } from '../../components/live/hooks'

export const useOneScreen = (): boolean => useMedia('(min-width: 1024px) and (min-height: 680px)')

export function wholeRows(bottoms: readonly number[], room: number): number {
  const cut = bottoms.findIndex((bottom) => bottom > room + 0.5)
  return cut < 0 ? bottoms.length : cut
}

export type Overflow = 'hide' | 'scroll'

function fit(list: HTMLElement, overflow: Overflow): void {
  list.style.maxHeight = ''
  const top = list.getBoundingClientRect().top - list.scrollTop
  const rows = [...list.children]
  const bottoms = rows.map((row) => row.getBoundingClientRect().bottom - top)
  const whole = wholeRows(bottoms, list.clientHeight)
  if (overflow === 'hide') rows.forEach((row, i) => row.toggleAttribute('data-cut', i >= whole))
  else if (whole > 0 && whole < rows.length) list.style.maxHeight = `${Math.ceil(bottoms[whole - 1])}px`
}

function release(list: HTMLElement): void {
  list.style.maxHeight = ''
  for (const row of list.children) row.removeAttribute('data-cut')
}

export function useWholeRows(on: boolean, overflow: Overflow): RefObject<HTMLUListElement | null> {
  const list = useRef<HTMLUListElement>(null)
  useLayoutEffect(() => {
    if (!list.current) return
    if (on) fit(list.current, overflow)
    else release(list.current)
  })
  useEffect(() => {
    const column = list.current?.parentElement
    if (!on || !column || typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(() => {
      if (list.current) fit(list.current, overflow)
    })
    seen.observe(column)
    return () => seen.disconnect()
  })
  return list
}

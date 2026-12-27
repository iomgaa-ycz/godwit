import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { readPageAhead } from '../../data'
import { useNarrow } from '../../lib/narrow'
import type { NavKey } from './nav'

/** How long a pointer or the focus stays on an item before it counts as going there, in ms: crossing the bar on the way to another item reads nothing. */
const REST_MS = 50

/**
 * The handlers that let an item of the navigation read its page's figures
 * before the press: once the pointer or the focus rests on it, and at once
 * under a finger. Nothing is read without that. The router's own preloading is
 * not used, for it would run the session check of the page, whose answer may
 * send the user to the sign-in page.
 */
export function useAhead(): (page: NavKey) => { onMouseEnter(): void; onMouseLeave(): void; onFocus(): void; onBlur(): void; onTouchStart(): void } {
  const client = useQueryClient()
  const narrow = useNarrow()
  const timer = useRef<number | undefined>(undefined)
  const leave = () => window.clearTimeout(timer.current)
  useEffect(() => leave, [])
  return (page) => {
    const rest = () => {
      leave()
      timer.current = window.setTimeout(() => readPageAhead(client, page, narrow), REST_MS)
    }
    return { onMouseEnter: rest, onMouseLeave: leave, onFocus: rest, onBlur: leave, onTouchStart: () => readPageAhead(client, page, narrow) }
  }
}

import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { readPageAhead, type TopPage } from '../../data'
import { useNarrow } from '../../lib/narrow'

const REST_MS = 50

export function useAhead(): (page: TopPage) => { onMouseEnter(): void; onMouseLeave(): void; onFocus(): void; onBlur(): void; onTouchStart(): void } {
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

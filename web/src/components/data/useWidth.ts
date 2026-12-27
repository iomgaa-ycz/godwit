import { useCallback, useState, type RefCallback } from 'react'

/** The width of an element in pixels, kept while it is resized; `initial` until it is laid out. */
export function useWidth<T extends HTMLElement>(initial: number): [RefCallback<T>, number] {
  const [width, setWidth] = useState(initial)
  const ref = useCallback((el: T | null) => {
    if (!el) return
    const read = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth)
    }
    read()
    if (typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(read)
    seen.observe(el)
    return () => seen.disconnect()
  }, [])
  return [ref, width]
}

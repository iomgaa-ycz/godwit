import { useEffect, useRef, useState, type ReactNode } from 'react'

/**
 * Horizontal scroller for wide tables: the table scrolls inside itself,
 * the page never scrolls sideways. A 24px fade on the right says more columns
 * hide past the edge. `is-left` is set once scrolled, for sticky first columns.
 */
export function ScrollX({ children, className }: { children: ReactNode; className?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const [edges, setEdges] = useState({ left: false, right: false })
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const update = () => {
      const left = el.scrollLeft > 1
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 1
      setEdges((e) => (e.left === left && e.right === right ? e : { left, right }))
    }
    update()
    el.addEventListener('scroll', update, { passive: true })
    const ro = new ResizeObserver(update)
    ro.observe(el)
    if (el.firstElementChild) ro.observe(el.firstElementChild)
    return () => {
      el.removeEventListener('scroll', update)
      ro.disconnect()
    }
  }, [])
  const cls = ['scrollx', edges.left ? 'is-left' : '', edges.right ? 'is-right' : '', className ?? ''].filter(Boolean).join(' ')
  return (
    <div className={cls}>
      <div className="scrollx__in" ref={ref}>
        {children}
      </div>
    </div>
  )
}

import * as P from '@radix-ui/react-popover'
import { useEffect, useId, useRef, useState, type MouseEvent, type PointerEvent, type ReactElement, type ReactNode } from 'react'
import { isCommandOverlayActive } from './overlay'

type Phase = 'shut' | 'shown' | 'held'

const OPEN_MS = 300
const LEAVE_MS = 120
const SHOWN = 'peek.shown'
let warm = 0

export const PeekClose = P.Close

export function Peek({
  content,
  children,
  card = false,
  side = 'top',
  delay = OPEN_MS,
  press,
  onOpen,
}: {
  content: ReactNode | ((held: boolean) => ReactNode)
  children: ReactElement
  card?: boolean
  side?: 'top' | 'bottom'
  delay?: number
  press?: (pointer: string) => boolean
  onOpen?: (open: boolean) => void
}) {
  const id = useId()
  const [phase, setPhase] = useState<Phase>('shut')
  const box = useRef<HTMLDivElement>(null)
  const me = useRef({ phase: 'shut' as Phase, timer: 0, over: false, pointer: null as string | null, byFocus: false, wasHeld: false, returning: false })

  const go = (next: Phase) => {
    const m = me.current
    window.clearTimeout(m.timer)
    if (m.phase === next) return
    if (next === 'shown') document.dispatchEvent(new CustomEvent(SHOWN, { detail: id }))
    if (next === 'shut') {
      if (m.phase === 'shown') warm = performance.now() + OPEN_MS
      m.wasHeld = m.phase === 'held'
      m.byFocus = false
    }
    m.phase = next
    setPhase(next)
    onOpen?.(next !== 'shut')
  }
  const goSoon = (next: Phase, ms: number) => {
    window.clearTimeout(me.current.timer)
    if (ms === 0) go(next)
    else me.current.timer = window.setTimeout(() => go(next), ms)
  }
  const latest = useRef(go)
  useEffect(() => {
    latest.current = go
  })
  useEffect(() => {
    if (phase !== 'shown') return
    const other = (e: Event) => {
      if ((e as CustomEvent<string>).detail !== id) latest.current('shut')
    }
    document.addEventListener(SHOWN, other)
    return () => document.removeEventListener(SHOWN, other)
  }, [phase, id])
  useEffect(() => {
    const m = me.current
    return () => window.clearTimeout(m.timer)
  }, [])

  const over = (e: PointerEvent) => {
    const m = me.current
    if (e.pointerType === 'touch' || m.over || (m.phase === 'shut' && document.querySelector('.tip[role="dialog"]'))) return
    m.over = true
    if (m.phase === 'shut') goSoon('shown', performance.now() < warm ? 0 : delay)
    else window.clearTimeout(m.timer)
  }
  const away = () => {
    const m = me.current
    m.over = false
    window.clearTimeout(m.timer)
    if (m.phase === 'shown' && !m.byFocus) goSoon('shut', LEAVE_MS)
  }
  const click = (e: MouseEvent) => {
    // EXTERNAL: Prevent Radix Popover.Trigger default toggle so clicking a hover-shown card holds it open.
    e.preventDefault()
    const m = me.current
    const pointer = m.pointer ?? ''
    m.pointer = null
    if (press?.(pointer)) go('shut')
    else go(m.phase === 'held' ? 'shut' : 'held')
  }

  const held = phase === 'held'
  useEffect(() => {
    if (held && box.current?.querySelector('a[href], button') && !box.current.contains(document.activeElement)) {
      box.current.focus({ preventScroll: true })
    }
  }, [held])
  return (
    <P.Root
      open={phase !== 'shut'}
      onOpenChange={(open) => {
        if (!open) go('shut')
      }}
    >
      <P.Trigger
        asChild
        id={`${id}-of`}
        aria-controls={phase === 'shut' ? undefined : id}
        aria-describedby={phase === 'shut' ? undefined : id}
        onPointerMove={over}
        onPointerLeave={away}
        onPointerDown={(e) => {
          me.current.pointer = e.pointerType || 'mouse'
          window.clearTimeout(me.current.timer)
        }}
        onPointerCancel={() => {
          me.current.pointer = null
        }}
        onFocus={() => {
          const m = me.current
          if (m.pointer !== null || m.returning) return
          if (m.phase === 'shut') go('shown')
          m.byFocus = true
        }}
        onBlur={() => {
          me.current.pointer = null
          if (me.current.phase === 'shown') go('shut')
        }}
        onClick={click}
      >
        {children}
      </P.Trigger>
      <P.Portal>
        <P.Content
          ref={box}
          id={id}
          role={held ? 'dialog' : 'tooltip'}
          aria-labelledby={held ? `${id}-of` : undefined}
          className={card ? 'tip tip--card' : 'tip'}
          side={side}
          sideOffset={6}
          collisionPadding={8}
          onInteractOutside={(e) => {
            if (document.getElementById(`${id}-of`)?.contains(e.target as Node)) e.preventDefault()
          }}
          onOpenAutoFocus={(e) => {
            if (me.current.phase !== 'held') e.preventDefault()
          }}
          onCloseAutoFocus={(e) => {
            const m = me.current
            if (!m.wasHeld || isCommandOverlayActive()) return e.preventDefault()
            m.returning = true
            queueMicrotask(() => {
              m.returning = false
            })
          }}
          onPointerEnter={() => window.clearTimeout(me.current.timer)}
          onPointerLeave={(e) => {
            if (e.pointerType !== 'touch') away()
          }}
        >
          {typeof content === 'function' ? content(held) : content}
        </P.Content>
      </P.Portal>
    </P.Root>
  )
}

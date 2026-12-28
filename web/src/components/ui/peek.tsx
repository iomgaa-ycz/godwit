import * as P from '@radix-ui/react-popover'
import { useEffect, useId, useRef, useState, type MouseEvent, type PointerEvent, type ReactElement, type ReactNode } from 'react'
import { isCommandOverlayActive } from './overlay'

/** `shown` while it is pointed at or focused; `held` once a press keeps it open. */
type Phase = 'shut' | 'shown' | 'held'

/** The wait before a card opens under the pointer, and the time it stays while the pointer crosses the gap to it. */
const OPEN_MS = 300
const LEAVE_MS = 120
/** Tells a card that is only shown that another one takes its place. */
const SHOWN = 'peek.shown'
/** Until this moment a shown card has just gone, and the next one opens without the wait. */
let warm = 0

/** Closes the card it stands in, for a button that acts on what the card says. */
export const PeekClose = P.Close

/**
 * What a word or a figure stands for, one press away on any screen. The mouse
 * and the keyboard see it by pointing or by focus, as with a `Tooltip`; a
 * press or a tap holds it open until Esc, a press elsewhere, or the same press
 * again. The child is the trigger: one real button whose press means nothing
 * else, so a row around it does not open. For what a control does, use
 * `Tooltip`; for a panel to work in, `Popover`.
 */
export function Peek({
  content,
  children,
  card = false,
  side = 'top',
  delay = OPEN_MS,
  press,
  onOpen,
}: {
  /** As a function it gets whether the card is held: only then can something in it be pressed. */
  content: ReactNode | ((held: boolean) => ReactNode)
  children: ReactElement
  /** The look of a small table (surface, menu shadow) in place of the inverted hint. */
  card?: boolean
  side?: 'top' | 'bottom'
  delay?: number
  /** Gets the kind of pointer that pressed, '' for the keyboard; true when the press did something else, and the card goes. */
  press?: (pointer: string) => boolean
  onOpen?: (open: boolean) => void
}) {
  const id = useId()
  const [phase, setPhase] = useState<Phase>('shut')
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
    // Pointing at something else on the way past a held card shows nothing over it.
    if (e.pointerType === 'touch' || m.over || (m.phase === 'shut' && document.querySelector('.tip[role="dialog"]'))) return
    m.over = true
    if (m.phase === 'shut') goSoon('shown', performance.now() < warm ? 0 : delay)
    else window.clearTimeout(m.timer)
  }
  /** The pointer has gone: so does a card that is only shown, unless the keyboard focus still asks for it. */
  const away = () => {
    const m = me.current
    m.over = false
    window.clearTimeout(m.timer)
    if (m.phase === 'shown' && !m.byFocus) goSoon('shut', LEAVE_MS)
  }
  const click = (e: MouseEvent) => {
    // Radix would toggle the card by itself; here a press on a card that is only shown keeps it.
    e.preventDefault()
    const m = me.current
    const pointer = m.pointer ?? ''
    m.pointer = null
    if (press?.(pointer)) go('shut')
    else go(m.phase === 'held' ? 'shut' : 'held')
  }

  const held = phase === 'held'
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
          id={id}
          role={held ? 'dialog' : 'tooltip'}
          aria-labelledby={held ? `${id}-of` : undefined}
          className={card ? 'tip tip--card' : 'tip'}
          side={side}
          sideOffset={6}
          collisionPadding={8}
          onOpenAutoFocus={(e) => {
            if (me.current.phase !== 'held') e.preventDefault()
          }}
          onCloseAutoFocus={(e) => {
            const m = me.current
            if (!m.wasHeld || isCommandOverlayActive()) return e.preventDefault()
            // Radix gives the focus back right after this: the trigger must not take it for a wish to look again.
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

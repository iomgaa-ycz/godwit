import { useEffect, useRef, type RefObject } from 'react'
import { centreOf, chordWidth, moveMotes, pointOn, settleMotes, type Chord, type Mote, type Side, type Size, type Spot } from './graph'
import { useInks, type Inks } from './hooks'

export interface Scene {
  size: Size
  chords: readonly Chord[]
  from: ReadonlyMap<string, Spot>
  to: ReadonlyMap<string, Spot>
  focus: { side: Side; id: string } | null
}

const QUIET = 0.34
const DIMMED = 0.08
const DOT = 2.25
const DIAMOND = 3.5
const LONGEST_STEP_S = 0.05

function paint(ctx: CanvasRenderingContext2D, { size, chords, from, to, focus }: Scene, motes: readonly Mote[], inks: Inks): void {
  const centre = centreOf(size)
  const touched = (c: Chord | Mote): boolean => focus === null || c[focus.side] === focus.id
  ctx.clearRect(0, 0, size.width, size.height)
  for (const chord of chords) {
    const [a, b] = [from.get(chord.from), to.get(chord.to)]
    if (!a || !b) continue
    ctx.beginPath()
    ctx.moveTo(a.x, a.y)
    ctx.quadraticCurveTo(centre.x, centre.y, b.x, b.y)
    ctx.lineWidth = chordWidth(chord.calls)
    ctx.strokeStyle = chord.retrying > 0 ? inks.hot : inks.chord
    ctx.globalAlpha = focus === null ? QUIET : touched(chord) ? 1 : DIMMED
    ctx.stroke()
  }
  ctx.globalAlpha = 1
  for (const mote of motes) {
    const [a, b] = [from.get(mote.from), to.get(mote.to)]
    if (!a || !b || mote.at < 0 || !touched(mote)) continue
    const { x, y } = pointOn(a, centre, b, mote.kind === 'back' ? 1 - mote.at : mote.at)
    ctx.beginPath()
    ctx.fillStyle = inks[mote.kind]
    if (mote.kind === 'switch') {
      ctx.moveTo(x, y - DIAMOND)
      ctx.lineTo(x + DIAMOND, y)
      ctx.lineTo(x, y + DIAMOND)
      ctx.lineTo(x - DIAMOND, y)
    } else ctx.arc(x, y, DOT, 0, Math.PI * 2)
    ctx.fill()
  }
}

function resize(el: HTMLCanvasElement, size: Size): void {
  const scale = Math.min(window.devicePixelRatio || 1, 2)
  el.width = Math.round(size.width * scale)
  el.height = Math.round(size.height * scale)
  el.getContext('2d')?.setTransform(scale, 0, 0, scale, 0, 0)
}

export function useMotion(canvas: RefObject<HTMLCanvasElement | null>, scene: Scene, { drawn, still }: { drawn: boolean; still: boolean }): void {
  const inks = useInks()
  const motes = useRef<readonly Mote[]>([])
  const { chords, size } = scene

  useEffect(() => {
    motes.current = still ? [] : settleMotes(motes.current, chords)
  }, [chords, still])

  useEffect(() => {
    const el = canvas.current
    if (!el || !drawn) return
    resize(el, size)
  }, [canvas, drawn, size])

  useEffect(() => {
    const ctx = drawn ? canvas.current?.getContext('2d') : null
    if (!ctx) return
    const colours = JSON.parse(inks) as Inks
    let next = 0
    let last = performance.now()
    const step = (now: number) => {
      motes.current = moveMotes(motes.current, Math.min(LONGEST_STEP_S, Math.max(0, now - last) / 1000))
      last = now
      paint(ctx, scene, motes.current, colours)
      next = motes.current.length > 0 ? requestAnimationFrame(step) : 0
    }
    step(last)
    return () => cancelAnimationFrame(next)
  }, [canvas, drawn, scene, inks, still])
}

// What the time of a call went into. An attempt is cut where its record cuts it,
// at the first token; the parts of a whole call are a partition of it, every
// moment in one of them, so they add up and no wait counts twice.

import { isQueueWait } from '../../data/views/call'
import type { AttemptStep, Span, Step } from './steps'

/** In the order the bar lays them out: what kept the caller waiting, then the answer, then what the record puts nowhere. */
export const PHASES = ['wait', 'failed', 'queue', 'first', 'stream', 'rest'] as const
export type Phase = (typeof PHASES)[number]

export interface Stretch extends Span {
  phase: Phase
  /** The failure the call ended on. */
  final?: boolean
}

/**
 * The stretches of every attempt in a row, one list each. A failed attempt is
 * one stretch. Any other is the wait for its first event and then the writing;
 * an answer sent whole has only the first, and so has one still under way, whose
 * record names no event yet.
 */
export function stretchesOf(step: AttemptStep): Stretch[][] {
  if (step.tries.length === 0) return step.span ? [[{ ...step.span, phase: step.failed ? 'failed' : step.live || step.item.next === 'answered' ? 'first' : 'rest', final: step.last }]] : []
  return step.tries.flatMap(({ record: r, span }, i): Stretch[][] => {
    if (span === null) return []
    if (step.failed) return [[{ ...span, phase: 'failed', final: step.last && i === step.tries.length - 1 }]]
    const end = step.live || (r.end === null && step.item.next === 'answered') ? 'success' : r.end
    if (end !== 'success' && end !== 'stopped') return [[{ ...span, phase: 'rest' }]]
    const cut = r.first_event_ms === null ? span.to : Math.min(span.to, span.from + r.first_event_ms)
    return [[{ ...span, to: cut, phase: 'first' }, ...(span.to > cut ? [{ ...span, from: cut, phase: 'stream' as const }] : [])]]
  })
}

export interface Part {
  phase: Phase
  ms: number
  /** False when it holds a stretch whose end is only the latest it can have been. */
  exact: boolean
}

/**
 * The call from `from` to `to` as parts, in the order of PHASES. An attempt
 * goes before a wait, a wait before the time an attempt says it stood in line:
 * the record gives that same time as a wait too, unless it left the wait out.
 * What no step covers is the rest, named from one percent on. A call with no
 * step on the axis has no parts.
 */
export function partsOf(steps: readonly Step[], from: number, to: number): Part[] {
  const attempts = steps.filter((s) => s.kind === 'attempt')
  const claims: Stretch[] = [
    ...attempts.flatMap((s) => stretchesOf(s).flat()),
    ...steps.flatMap((s): Stretch[] => (s.kind === 'wait' && s.span ? [{ ...s.span, phase: isQueueWait(s.item.stage) ? 'queue' : 'wait' }] : s.kind === 'attempt' ? s.waits.map((w) => ({ ...w, phase: 'wait' })) : [])),
    ...attempts.flatMap((s) => s.tries.flatMap(({ record: r, span }): Stretch[] => (span && r.admission_wait_ms > 0 ? [{ from: span.from - r.admission_wait_ms, to: span.from, exact: true, phase: 'queue' }] : []))),
  ]
  const edges = [...new Set([from, to, ...claims.flatMap((c) => [c.from, c.to]).filter((t) => t > from && t < to)])].sort((a, b) => a - b)
  const out = new Map<Phase, Part>()
  edges.slice(1).forEach((b, i) => {
    const a = edges[i]
    const claim = claims.find((c) => c.from <= a && c.to >= b)
    const phase = claim?.phase ?? 'rest'
    const part = out.get(phase) ?? { phase, ms: 0, exact: true }
    out.set(phase, { phase, ms: part.ms + b - a, exact: part.exact && (claim?.exact ?? true) })
  })
  const parts = PHASES.flatMap((p) => out.get(p) ?? []).filter((p) => p.phase !== 'rest' || p.ms * 100 >= to - from)
  return parts.some((p) => p.phase !== 'rest') ? parts : []
}

/** A share in whole percents: what is less than one is "<1%", and only all of it is "100%". */
export const wholePct = (x: number): string => (x < 0.01 ? '<1%' : x > 0.99 && x < 1 ? '>99%' : `${Math.round(x * 100)}%`)

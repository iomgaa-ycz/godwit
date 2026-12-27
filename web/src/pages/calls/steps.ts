// The rows of a call's timeline and the axis they are drawn on, from the
// record alone. An attempt is as long as the record measured it; one that
// failed before its first event has no length of its own, so the next recorded
// step bounds it and the row says "at most".

import type { CallAttemptRecord, CallDetail, CallPathItem } from '../../data'
import { isFailedAttempt, lastFailureIndex } from '../../data/views/call'

type Item<K extends CallPathItem['kind']> = Extract<CallPathItem, { kind: K }>

/** A stretch of time in ms. `exact` is false when its end is only the latest it can have been. */
export interface Span {
  from: number
  to: number
  exact: boolean
}

export interface Try {
  record: CallAttemptRecord
  span: Span | null
}

export interface AttemptStep {
  kind: 'attempt'
  key: string
  /** The last path item of the row; those before it differ in account and time only. */
  item: Item<'attempt'>
  count: number
  accounts: string[]
  /** The kept record of every attempt in the row; empty when the record does not tell them apart. */
  tries: Try[]
  /** The waits between rounds that lie inside the row. */
  waits: Span[]
  span: Span | null
  failed: boolean
  /** It holds the failure the call ended on. */
  last: boolean
  /** Its attempt has no answer yet. */
  live: boolean
}

export interface WaitStep {
  kind: 'wait'
  key: string
  item: Item<'wait'>
  span: Span | null
  live: boolean
}

export interface SkipStep {
  kind: 'skip'
  key: string
  item: Item<'skip'>
}

export type Step = AttemptStep | WaitStep | SkipStep

/** A record time in ms, or null when there is none: the gateway writes a missing start as the year 1. */
export function timeOf(iso: string | null): number | null {
  const at = Date.parse(iso ?? '')
  return at > 0 ? at : null
}

/** When the record stops: the end of the call, or the moment a running one was read. */
export function endOf(call: Pick<CallDetail, 'started_at' | 'ended_at' | 'snapshot_at'>): number {
  return timeOf(call.ended_at ?? call.snapshot_at) ?? timeOf(call.started_at) ?? 0
}

/**
 * The records behind each attempt row of the path. The gateway builds both
 * from the same attempts, by round and then by start, so they go in step; a
 * row its records do not fit gets none.
 */
function recordsByRow(path: readonly CallPathItem[], records: readonly CallAttemptRecord[]): Map<CallPathItem, CallAttemptRecord[]> {
  const out = new Map<CallPathItem, CallAttemptRecord[]>()
  const rows = path.filter((x) => x.kind === 'attempt')
  if (rows.reduce((n, x) => n + x.count, 0) !== records.length) return out
  const sorted = [...records].sort((a, b) => a.round - b.round || (timeOf(a.start) ?? 0) - (timeOf(b.start) ?? 0) || a.seq - b.seq)
  let at = 0
  for (const row of rows) {
    const part = sorted.slice(at, at + row.count)
    at += row.count
    if (part.every((r) => r.account === row.account) && timeOf(part[0].start) === timeOf(row.from)) out.set(row, part)
  }
  return out
}

/** How long one attempt took: up to its last event when it got one, up to `latest` so far while it runs, else at most up to `latest`. */
function spanOf(r: CallAttemptRecord, latest: number, live: boolean): Span | null {
  const from = timeOf(r.start)
  if (from === null) return null
  if (!live && r.first_event_ms !== null) return { from, to: from + r.first_event_ms + r.generation_ms, exact: true }
  return { from, to: Math.max(from, latest), exact: live }
}

const effectKey = (a: Item<'attempt'>): string => [a.effect?.breaker, a.effect?.cooldown?.scope, a.effect?.cooldown?.reason].join()

const alike = (a: Item<'attempt'>, b: Item<'attempt'>): boolean =>
  a.model === b.model && a.status === b.status && a.category === b.category && [...a.marks].sort().join() === [...b.marks].sort().join() && effectKey(a) === effectKey(b)

/**
 * Puts an attempt into the row before it when both failed alike: the same
 * account again after a wait between rounds, or the next account of one round.
 */
function join(steps: Step[], next: AttemptStep): boolean {
  let at = steps.length - 1
  while (at >= 0 && steps[at].kind === 'wait' && (steps[at] as WaitStep).item.stage === 'round') at--
  const prev = steps[at]
  if (prev?.kind !== 'attempt' || !prev.failed || !next.failed || !alike(prev.item, next.item)) return false
  if (prev.tries.at(-1)?.record.seq !== (next.tries.at(0)?.record.seq ?? 0) - 1) return false
  const between = steps.slice(at + 1).flatMap((s) => (s.kind === 'wait' && s.span ? [s.span] : []))
  const again = between.length > 0 && prev.accounts.length === 1 && prev.accounts[0] === next.accounts[0]
  const sameRound = at === steps.length - 1 && prev.waits.length === 0 && prev.tries[0].record.round === next.tries[0].record.round && !next.accounts.some((a) => prev.accounts.includes(a))
  if (!again && !sameRound) return false
  steps.splice(at, steps.length - at, {
    ...next,
    key: prev.key,
    count: prev.count + next.count,
    accounts: again ? prev.accounts : [...prev.accounts, ...next.accounts],
    tries: [...prev.tries, ...next.tries],
    waits: [...prev.waits, ...between],
    span: prev.span && next.span ? { ...next.span, from: prev.span.from } : null,
  })
  return true
}

/** The call's path as rows: every attempt, wait and skip the record kept, in its order. */
export function stepsOf(call: Pick<CallDetail, 'attempt_path' | 'attempt_records' | 'started_at' | 'ended_at' | 'snapshot_at' | 'segment' | 'omitted_attempts'>): Step[] {
  const path = call.attempt_path ?? []
  const end = endOf(call)
  const records = recordsByRow(path, call.attempt_records ?? [])
  const lastFailure = lastFailureIndex(call)
  const starts = path.map((x) => (x.kind === 'attempt' ? timeOf(x.from) : x.kind === 'wait' ? timeOf(x.start) : null))
  const steps: Step[] = []
  path.forEach((item, i) => {
    if (item.kind === 'skip') {
      steps.push({ kind: 'skip', key: `skip-${i}`, item })
      return
    }
    const from = starts[i]
    if (item.kind === 'wait') {
      const span = from === null ? null : { from, to: item.duration_ms === null ? Math.max(from, end) : from + item.duration_ms, exact: true }
      steps.push({ kind: 'wait', key: `wait-${i}`, item, span, live: item.duration_ms === null })
      return
    }
    const kept = records.get(item) ?? []
    const latest = starts.slice(i + 1).find((t) => t !== null) ?? end
    const live = call.ended_at === null && item.next === null
    const tries = kept.map((record, k) => ({ record, span: spanOf(record, timeOf(kept[k + 1]?.start ?? null) ?? latest, live) }))
    const closing = tries.at(-1)?.span
    const step: AttemptStep = {
      kind: 'attempt',
      key: tries.length > 0 ? `attempt-${tries[0].record.seq}` : `attempt-at-${i}`,
      item,
      count: item.count,
      accounts: item.account === null ? [] : [item.account],
      tries,
      waits: [],
      span: from === null ? null : closing ? { ...closing, from } : { from, to: Math.max(from, latest), exact: live },
      failed: isFailedAttempt(item),
      last: i === lastFailure,
      live,
    }
    if (!join(steps, step)) steps.push(step)
  })
  return steps
}

/** The number of a row's first and last attempt in the call, when the record tells. */
export function numbersOf(step: AttemptStep): [number, number] | null {
  const first = step.tries.at(0)
  const last = step.tries.at(-1)
  return first && last ? [first.record.seq, last.record.seq] : null
}

export interface Axis {
  /** Where a moment sits, from 0 to 1. */
  at: (t: number) => number
  /** Whether a wait is drawn shorter than it was. */
  cut: (s: Span) => boolean
  /** Some wait is, so even ticks would lie. */
  cuts: boolean
}

/** Every attempt as a stretch of its own; a row without records is one stretch. */
export const attemptSpans = (step: AttemptStep): Span[] => (step.tries.length > 0 ? step.tries.flatMap((x) => x.span ?? []) : step.span ? [step.span] : [])

/**
 * The time axis from `from` to `to`, to scale unless a stretch in which no
 * attempt ran is very long against the usual one. Then such stretches are
 * drawn shorter, on a curve that keeps their order (a longer wait never looks
 * shorter), so a try of two seconds beside a wait of twenty minutes is still
 * a bar. `real` keeps the axis to scale in any case.
 */
export function axisOf(from: number, to: number, steps: readonly Step[], real = false): Axis {
  const busy = steps.flatMap((s) => (s.kind === 'attempt' ? attemptSpans(s) : []))
  const idle = steps.flatMap((s) => (s.kind === 'wait' ? (s.span ?? []) : s.kind === 'attempt' ? s.waits : []))
  const inside = [...busy, ...idle].flatMap((s) => [s.from, s.to]).filter((t) => t > from && t < to)
  const points = [from, ...[...new Set(inside)].sort((a, b) => a - b), Math.max(to, from + 1)]
  const lengths = busy.map((s) => s.to - s.from).sort((a, b) => a - b)
  const knee = Math.max(8_000, 3 * (lengths[Math.floor(lengths.length / 2)] ?? 0))
  const stretches = points.slice(1).map((b, i) => ({ from: points[i], to: b, length: b - points[i], idle: !busy.some((s) => s.from < b && s.to > points[i]) }))
  const bent = !real && stretches.some((s) => s.idle && s.length > 5 * knee)
  const short: { from: number; to: number }[] = []
  const drawn = [0]
  for (const s of stretches) {
    const width = bent && s.idle && s.length > knee ? knee * (1 + Math.log(s.length / knee)) : s.length
    if (width < 0.9 * s.length) short.push(s)
    drawn.push(drawn[drawn.length - 1] + width)
  }
  const whole = drawn[drawn.length - 1]
  return {
    at: (t) => {
      const i = points.findIndex((p) => p >= t)
      if (i < 0) return 1
      if (i === 0) return 0
      return (drawn[i - 1] + ((t - points[i - 1]) / (points[i] - points[i - 1])) * (drawn[i] - drawn[i - 1])) / whole
    },
    cut: (s) => short.reduce((n, x) => n + Math.max(0, Math.min(x.to, s.to) - Math.max(x.from, s.from)), 0) > (s.to - s.from) / 2,
    cuts: short.length > 0,
  }
}

const TICKS = [100, 200, 500, 1e3, 2e3, 5e3, 10e3, 15e3, 30e3, 60e3, 120e3, 300e3, 600e3, 900e3, 1800e3, 3600e3, 7200e3, 14400e3, 43200e3, 86400e3]

/** Round marks along an axis to scale, in ms from its start: five at most, all of them before its end. */
export function axisTicks(length: number): number[] {
  const step = TICKS.find((s) => length / s <= 6) ?? 7 * 86400e3
  return Array.from({ length: Math.max(0, Math.ceil(length / step) - 1) }, (_, i) => (i + 1) * step)
}

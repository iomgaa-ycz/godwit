// Statistics as the pages read them: the five segments, buckets filled to a
// whole window, and what a wait can say. Nothing here sums across groups.

import type { CallsWindow, StatsBucket, StatsMetrics } from '../contract'

/** Milliseconds from 0001-01-01T00:00:00Z (Go's zero time) to the Unix epoch. */
export const GO_ZERO_MS = 62_135_596_800_000

/** The five segments, each on its own: undetermined is not folded into other. */
export interface Segments {
  first_try: number
  recovered: number
  undetermined: number
  not_recovered: number
  other: number
}

export const segmentsOf = (m: Pick<StatsMetrics, 'segments'>): Segments => ({
  first_try: m.segments.first_try,
  recovered: m.segments.recovered,
  undetermined: m.segments.undetermined,
  not_recovered: m.segments.not_recovered,
  other: m.segments.other,
})

export const segmentTotal = (s: Segments): number => s.first_try + s.recovered + s.undetermined + s.not_recovered + s.other

/** A nine-digit instant of a millisecond. */
export const nineOf = (ms: number): string => new Date(ms).toISOString().replace(/\.(\d{3})Z$/, '.$1000000Z')

/** No window the gateway answers has this many buckets; the cap only keeps a bad answer from filling memory. */
const MAX_BUCKETS = 100_000

/** The first bucket's start: bucket edges follow Go's `time.Truncate`, counted from the Go zero time, always in UTC. */
export const firstBucketStart = (fromMs: number, bucketMs: number): number => Math.floor((fromMs + GO_ZERO_MS) / bucketMs) * bucketMs - GO_ZERO_MS

/**
 * Every bucket of the window, in order: the answer holds only the non-empty
 * ones, so the empty ones between are made with zero calls. Ends are nine-digit
 * strings and the window is open at its end, so a bucket starting at `to` is out.
 */
export function fillBuckets(window: Pick<CallsWindow, 'from' | 'to'>, bucketMs: number, buckets: readonly StatsBucket[]): StatsBucket[] {
  const fromMs = Date.parse(window.from)
  if (!(bucketMs > 0) || Number.isNaN(fromMs) || Number.isNaN(Date.parse(window.to))) return [...buckets]
  const start = firstBucketStart(fromMs, bucketMs)
  const have = new Map(buckets.map((b) => [Date.parse(b.from), b]))
  const out: StatsBucket[] = []
  for (let at = start; nineOf(at) < window.to && out.length < MAX_BUCKETS; at += bucketMs) {
    const hit = have.get(at)
    out.push(hit ?? { from: nineOf(at), to: nineOf(at + bucketMs), calls: 0, segments: { first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 } })
  }
  return out
}

/** What one wait quantile can say: no such stage (never waited), a quantile the gateway does not know, or a number. */
export type WaitCell = { kind: 'never' } | { kind: 'unknown' } | { kind: 'ms'; ms: number; partial: boolean }

export function waitCell(m: Pick<StatsMetrics, 'waits' | 'waits_partial'>, stage: string, quantile: 'median_ms' | 'p95_ms'): WaitCell {
  const wait = m.waits === undefined || !Object.hasOwn(m.waits, stage) ? undefined : m.waits[stage]
  if (wait === undefined) return { kind: 'never' }
  const ms = wait[quantile]
  return ms === null ? { kind: 'unknown' } : { kind: 'ms', ms, partial: m.waits_partial }
}

export interface DeliveryMetrics {
  totalCalls: number
  refused: number
  accepted: number
  delivered: number
  rate: number | null
  firstTry: number
  recovered: number
  notRecovered: number
  other: number
  undetermined: number
}

export function deliveryOf(m: Pick<StatsMetrics, 'calls' | 'segments' | 'outcomes'>): DeliveryMetrics {
  const refused = m.outcomes?.refused ?? 0
  const accepted = Math.max(0, m.calls - refused)
  const firstTry = m.segments.first_try
  const recovered = m.segments.recovered
  const notRecovered = m.segments.not_recovered
  const other = Math.max(0, m.segments.other - refused)
  const undetermined = m.segments.undetermined
  const delivered = firstTry + recovered
  const rate = accepted > 0 ? delivered / accepted : null
  return { totalCalls: m.calls, refused, accepted, delivered, rate, firstTry, recovered, notRecovered, other, undetermined }
}

export function subtractRefusedBuckets(buckets: readonly StatsBucket[], refused: readonly StatsBucket[] | undefined): StatsBucket[] {
  if (!refused || refused.length === 0) return [...buckets]
  const byFrom = new Map(refused.map((b) => [Date.parse(b.from), b.calls]))
  return buckets.map((b) => {
    const sub = byFrom.get(Date.parse(b.from)) ?? 0
    if (sub <= 0) return b
    return {
      ...b,
      calls: Math.max(0, b.calls - sub),
      segments: {
        ...b.segments,
        other: Math.max(0, b.segments.other - sub),
      },
    }
  })
}

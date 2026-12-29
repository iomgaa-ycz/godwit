// An account's day in hours: how many calls ended in each, and whether the
// account cooled, was cut off by its breaker or was locked then. Pure; the
// status band draws one block for every hour.

import type { CallsStatsView, CallsWindow, SpanChannel, StatsBucket } from '../contract'
import type { AccountSpan } from './events'
import { fillBuckets } from './stats'

const HOUR = 3_600_000

/** The calls from which an hour has the soft, the plain and the strong green. */
export const SHADES = [1, 10, 100] as const

/** The worst thing that happened to the account in an hour names it, then its calls: none of either is idle, or quiet where the calls were not counted. `none` lies before the ledger's records. */
export type HourState = 'none' | SpanChannel | 'active' | 'idle' | 'quiet'

export interface Hour {
  from: number
  to: number
  state: HourState
  /** Calls that ended in it; null where they were not counted. */
  calls: number | null
  /** Those of them that nothing rescued. */
  lost: number
  /** How strong its green is, 1 to 3; 0 without calls. */
  shade: number
}

/** The buckets of one account, and the window and the width they were counted in. */
export type AccountLoad = { window: Pick<CallsWindow, 'from' | 'to'> & Partial<Pick<CallsWindow, 'clipped'>>; bucket_ms: CallsStatsView['bucket_ms']; buckets: readonly StatsBucket[] }

const WORST = ['credential', 'breaker', 'cooldown'] as const
const hourOf = (t: number): number => Math.floor(t / HOUR) * HOUR

/**
 * The clock hours of a window, oldest first, the first and the last cut to it.
 * Narrower buckets add up to their hour. A day that starts at half past
 * touches 25 clock hours: with `most`, the first ones are one hour of the
 * list, so its blocks are always as many as the day has hours. What happened
 * to the account may be kept for longer than its calls: an hour before the
 * first call on record is `none` unless something is known of it.
 */
export function hoursOf(spans: readonly AccountSpan[], window: Pick<CallsWindow, 'from' | 'to' | 'requested_from'>, load: AccountLoad | null, most = Infinity): Hour[] {
  const [from, to, kept] = [window.requested_from ?? window.from, window.to, window.from].map((iso) => Date.parse(iso))
  const recorded = load?.window.clipped ? Date.parse(load.window.from) : -Infinity
  const counted = new Map<number, { calls: number; lost: number }>()
  for (const b of load ? fillBuckets(load.window, load.bucket_ms, load.buckets) : []) {
    const at = hourOf(Date.parse(b.from))
    const was = counted.get(at)
    counted.set(at, { calls: (was?.calls ?? 0) + b.calls, lost: (was?.lost ?? 0) + b.segments.not_recovered })
  }
  const starts: number[] = []
  for (let at = hourOf(from); at < to; at += HOUR) starts.push(at)
  if (starts.length > most) starts.splice(1, starts.length - most)
  return starts.map((at, i) => {
    const [start, end] = [Math.max(at, from), Math.min(starts[i + 1] ?? to, to)]
    const counts = [...counted].filter(([hour]) => hour >= at && hour < end).map(([, n]) => n)
    const calls = counts.length === 0 ? null : counts.reduce((sum, n) => sum + n.calls, 0)
    const trouble = WORST.find((channel) => spans.some((s) => s.channel === channel && touches(s, start, end)))
    return {
      from: start,
      to: end,
      state: end <= kept ? 'none' : (trouble ?? (end <= recorded ? 'none' : calls === null ? 'quiet' : calls > 0 ? 'active' : 'idle')),
      calls,
      lost: counts.reduce((sum, n) => sum + n.lost, 0),
      shade: SHADES.filter((n) => (calls ?? 0) >= n).length,
    }
  })
}

/** Whether a span has a part of the time from `start` to `end`; one that ended where it began still happened. */
function touches(s: AccountSpan, start: number, end: number): boolean {
  const from = Date.parse(s.from)
  return from < end && (s.to === null || Math.max(Date.parse(s.to), from + 1) > start)
}

/** The hour with the most calls, the latest of equals; null when none had any. */
export const busiestOf = (hours: readonly Hour[]): Hour | null => hours.reduce<Hour | null>((best, h) => ((h.calls ?? 0) > 0 && (h.calls ?? 0) >= (best?.calls ?? 0) ? h : best), null)

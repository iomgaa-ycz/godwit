import type { CallsStatsView, CallsWindow, SpanChannel, StatsBucket } from '../contract'
import type { AccountSpan } from './events'
import { fillBuckets } from './stats'

const HOUR = 3_600_000

export const SHADES = [1, 10, 100] as const

export type HourState = 'none' | SpanChannel | 'active' | 'idle' | 'quiet'

export interface Hour {
  from: number
  to: number
  state: HourState
  calls: number | null
  lost: number
  shade: number
}

export type AccountLoad = { window: Pick<CallsWindow, 'from' | 'to'> & Partial<Pick<CallsWindow, 'clipped'>>; bucket_ms: CallsStatsView['bucket_ms']; buckets: readonly StatsBucket[] }

const WORST = ['credential', 'breaker', 'cooldown'] as const
const hourOf = (t: number): number => Math.floor(t / HOUR) * HOUR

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

function touches(s: AccountSpan, start: number, end: number): boolean {
  const from = Date.parse(s.from)
  return from < end && (s.to === null || Math.max(Date.parse(s.to), from + 1) > start)
}

export const busiestOf = (hours: readonly Hour[]): Hour | null => hours.reduce<Hour | null>((best, h) => ((h.calls ?? 0) > 0 && (h.calls ?? 0) >= (best?.calls ?? 0) ? h : best), null)

// The time window of a counted page. The address keeps the console's own keys
// (`period`, or `from`/`to` in milliseconds); this turns them into the
// parameters a route takes, and says "no" before a request the gateway would
// answer with a 400.

import type { CallsWindow } from '../contract'

/** The last millisecond of year 9999: the latest instant an RFC 3339 request can name. */
const LAST_MS = 253_402_300_799_999

export type WindowParams = { period: string } | { start_time: string; end_time: string }

export type WindowPlan = { ok: true; params: WindowParams } | { ok: false }

const present = (v: unknown): boolean => v !== undefined && v !== null && v !== ''

export interface WindowKeys {
  period?: unknown
  from?: unknown
  to?: unknown
  range?: unknown
}

/** Both ends of a hand-made span are in the address, whatever they hold. */
export const hasSpan = (s: WindowKeys): boolean => present(s.from) && present(s.to)

/**
 * A span needs two whole numbers of milliseconds inside the years 1970 to 9999, the end after the start, the start not in the
 * future. One end alone is dropped (the period stands). The 24-hour period is
 * `last:24h`; everything else reads as the default seven days.
 */
export function requestWindow(s: WindowKeys, now: number): WindowPlan {
  if (hasSpan(s)) {
    const { from, to } = s
    if (typeof from !== 'number' || typeof to !== 'number' || !Number.isSafeInteger(from) || !Number.isSafeInteger(to) || from < 0 || to > LAST_MS || to <= from || from > now) return { ok: false }
    return { ok: true, params: { start_time: new Date(from).toISOString(), end_time: new Date(to).toISOString() } }
  }
  const day = s.period === '24h' || (!present(s.period) && (s.range === '12h' || s.range === '24h'))
  return { ok: true, params: { period: day ? 'last:24h' : '7d' } }
}

/**
 * The address with the old `range` word written as the window's own keys: `range=12h|24h` becomes `period=24h` and the word
 * goes. A `period` or a span already in the address wins, exactly as it does in `requestWindow`, so then only the word goes.
 * Every other key stays as it is, a span the page refuses included.
 */
export function withoutRange<T extends Record<string, unknown>>(a: T): Record<string, unknown> {
  if (!Object.hasOwn(a, 'range')) return a
  const { range, ...rest } = a
  if (!hasSpan(rest) && !present(rest.period) && (range === '12h' || range === '24h')) return { ...rest, period: '24h' }
  return rest
}

/** What the page's window is called: a hand-made span, the last day, or the default week; as the request asks for it, so the words and the numbers agree. */
export function windowWord(w: WindowPlan): 'span' | '24h' | '7d' {
  if (!w.ok) return '7d'
  if ('start_time' in w.params) return 'span'
  return w.params.period === 'last:24h' ? '24h' : '7d'
}

/** The effective window an answer reported, handed back unchanged to the follow-up requests of the same page; null when it covers nothing. */
export function sameWindow(w: Pick<CallsWindow, 'from' | 'to'>): { start_time: string; end_time: string } | null {
  return w.from < w.to ? { start_time: w.from, end_time: w.to } : null
}

/** An answer's window covers no time (both ends are fixed-width instants, so strings compare). */
export const emptyWindow = (w: Pick<CallsWindow, 'from' | 'to'>): boolean => !(w.from < w.to)

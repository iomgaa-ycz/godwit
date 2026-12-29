import type { CallsWindow } from '../contract'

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

export const hasSpan = (s: WindowKeys): boolean => present(s.from) && present(s.to)

export function requestWindow(s: WindowKeys, now: number): WindowPlan {
  if (hasSpan(s)) {
    const { from, to } = s
    if (typeof from !== 'number' || typeof to !== 'number' || !Number.isSafeInteger(from) || !Number.isSafeInteger(to) || from < 0 || to > LAST_MS || to <= from || from > now) return { ok: false }
    return { ok: true, params: { start_time: new Date(from).toISOString(), end_time: new Date(to).toISOString() } }
  }
  const day = s.period === '24h' || (!present(s.period) && (s.range === '12h' || s.range === '24h'))
  return { ok: true, params: { period: day ? 'last:24h' : '7d' } }
}

export function withoutRange<T extends Record<string, unknown>>(a: T): Record<string, unknown> {
  if (!Object.hasOwn(a, 'range')) return a
  const { range, ...rest } = a
  if (!hasSpan(rest) && !present(rest.period) && (range === '12h' || range === '24h')) return { ...rest, period: '24h' }
  return rest
}

export function windowWord(w: WindowPlan): 'span' | '24h' | '7d' {
  if (!w.ok) return '7d'
  if ('start_time' in w.params) return 'span'
  return w.params.period === 'last:24h' ? '24h' : '7d'
}

export function sameWindow(w: Pick<CallsWindow, 'from' | 'to'>): { start_time: string; end_time: string } | null {
  return w.from < w.to ? { start_time: w.from, end_time: w.to } : null
}

export const emptyWindow = (w: Pick<CallsWindow, 'from' | 'to'>): boolean => !(w.from < w.to)

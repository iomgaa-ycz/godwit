import type { CallEvent, EventImpact, EventImpactFilter, EventTotals, EventsConfig, PoolEvent, SpanChannel } from '../contract'

export { isEventId } from '../api'

export const EVENT_KINDS_ON_BAND = ['quota_exhausted', 'rate_limited', 'upstream_down', 'credential_locked'] as const

export const ENDED_IMPACTS: readonly EventImpact[] = ['absorbed', 'waited', 'unsaved', 'other']
export const RUNNING_IMPACTS: readonly EventImpact[] = ['moved', 'still_waiting']
export const IMPACT_ORDER: readonly EventImpact[] = ['absorbed', 'waited', 'unsaved', 'other', 'moved', 'still_waiting']

const isImpact = (v: string): v is EventImpact => (IMPACT_ORDER as readonly string[]).includes(v)
export const impactOf = (c: CallEvent): EventImpact | null => (isImpact(c.impact) ? c.impact : null)

export function subjectOf(e: Pick<PoolEvent, 'kind' | 'accounts' | 'models'>): { name: string; more: number } {
  const list = e.kind === 'upstream_down' || e.kind === 'slow_first_token' ? e.models : e.accounts
  return { name: list[0] ?? '', more: Math.max(0, list.length - 1) }
}

export type Tone = 'bad' | 'warn' | 'neutral'
export const toneOf = (e: Pick<PoolEvent, 'kind' | 'accounts' | 'ended_at'>, needsPerson: readonly string[] = []): Tone =>
  e.ended_at !== null ? 'neutral' : e.kind === 'credential_locked' || e.accounts.some((a) => needsPerson.includes(a)) ? 'bad' : 'warn'

export type Outcome = { kind: 'over' } | { kind: 'person' } | { kind: 'open'; recoversAt: number | null }

export function outcomeOf(e: Pick<PoolEvent, 'ended_at' | 'accounts' | 'recovers_at'>, needsPerson: readonly string[]): Outcome {
  if (e.ended_at !== null) return { kind: 'over' }
  if (e.accounts.some((a) => needsPerson.includes(a))) return { kind: 'person' }
  return { kind: 'open', recoversAt: e.recovers_at === null ? null : Date.parse(e.recovers_at) }
}

export type Reach = { kind: 'none' } | { kind: 'jobs'; jobs: number; calls: number } | { kind: 'calls'; calls: number }

export function reachOf(e: Pick<PoolEvent, 'affected_calls' | 'projects'>): Reach {
  if (e.affected_calls === 0) return { kind: 'none' }
  return e.projects.length > 0 ? { kind: 'jobs', jobs: e.projects.length, calls: e.affected_calls } : { kind: 'calls', calls: e.affected_calls }
}

export function callCounts(t: EventTotals): { ended: number; running: number } {
  return { ended: t.absorbed + t.waited + t.unsaved + t.other, running: t.moved + t.still_waiting }
}

export type Address = Record<string, string | number>

const FILTER_KEYS = Object.keys({ event: 1, event_impact: 1, project: 1, policy: 1, code: 1, code_missing: 1, period: 1, segment: 1 } satisfies Record<keyof EventImpactFilter, 1>) as (keyof EventImpactFilter)[]

export function impactAddress(f: EventImpactFilter): Address {
  const out: Address = {}
  for (const key of FILTER_KEYS) {
    const v = f[key]
    if (v === undefined) continue
    if (key === 'code_missing') out.code_missing = 1
    else if (key === 'segment') out.result = 'running'
    else out[key] = v
  }
  return out
}

export const eventCallsAddress = (id: string, running: boolean): Address => (running ? { event: id, result: 'running' } : { event: id, period: 'all' })

export const likeThisAddress = (id: string, impact: EventImpact): Address => ({ event: id, event_impact: impact, ...(RUNNING_IMPACTS.includes(impact) ? { result: 'running' } : { period: 'all' }) })

export interface AccountSpan {
  channel: SpanChannel
  from: string
  to: string | null
  event: PoolEvent
}

export function spansOn(events: readonly PoolEvent[], account: string, win: { from: string; to: string }): AccountSpan[] {
  const [from, to] = [Date.parse(win.from), Date.parse(win.to)]
  if (!(to > from)) return []
  return events
    .flatMap((event) => event.account_spans.filter((s) => s.account === account).map((s) => ({ channel: s.channel, from: s.started_at, to: s.ended_at, event })))
    .filter((s) => Date.parse(s.from) <= to && (s.to === null || Date.parse(s.to) >= from))
    .sort((a, b) => Date.parse(b.from) - Date.parse(a.from) || (a.event.id < b.event.id ? 1 : a.event.id > b.event.id ? -1 : 0))
}

export function channelCounts(spans: readonly { channel: SpanChannel }[]): { channel: SpanChannel; n: number }[] {
  return (['cooldown', 'breaker', 'credential'] as const).map((channel) => ({ channel, n: spans.filter((s) => s.channel === channel).length })).filter((c) => c.n > 0)
}

const same = (a: unknown, b: unknown): boolean => {
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false
  const ka = Object.keys(a)
  const kb = Object.keys(b)
  return ka.length === kb.length && ka.every((k) => Object.hasOwn(b, k) && same((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]))
}

export const sameConfig = (a: EventsConfig, b: EventsConfig): boolean => same(a, b)

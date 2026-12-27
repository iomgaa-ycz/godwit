// What the console says about a pool event: who it is about, how it ended,
// what it touched, which spans of an account a window has, and which calls an
// impact group opens. Pure; the components only draw what this decides.

import type { CallEvent, EventImpact, EventImpactFilter, EventTotals, EventsConfig, PoolEvent, SpanChannel } from '../contract'

export { isEventId } from '../api'

export const EVENT_KINDS_ON_BAND = ['quota_exhausted', 'rate_limited', 'upstream_down', 'credential_locked'] as const

/** Impacts a finished call can have; the other two belong to calls that are still going. */
export const ENDED_IMPACTS: readonly EventImpact[] = ['absorbed', 'waited', 'unsaved', 'other']
export const RUNNING_IMPACTS: readonly EventImpact[] = ['moved', 'still_waiting']
export const IMPACT_ORDER: readonly EventImpact[] = ['absorbed', 'waited', 'unsaved', 'other', 'moved', 'still_waiting']

const isImpact = (v: string): v is EventImpact => (IMPACT_ORDER as readonly string[]).includes(v)
export const impactOf = (c: CallEvent): EventImpact | null => (isImpact(c.impact) ? c.impact : null)

/** The thing a title names: the model for the kinds that are about a model, the account for the rest, and how many more there are. */
export function subjectOf(e: Pick<PoolEvent, 'kind' | 'accounts' | 'models'>): { name: string; more: number } {
  const list = e.kind === 'upstream_down' || e.kind === 'slow_first_token' ? e.models : e.accounts
  return { name: list[0] ?? '', more: Math.max(0, list.length - 1) }
}

export type Tone = 'bad' | 'warn' | 'neutral'
/** The dot's colour: grey once the event is over; while it goes on, red for one that needs a person (a locked credential always does), amber for the rest. */
export const toneOf = (e: Pick<PoolEvent, 'kind' | 'accounts' | 'ended_at'>, needsPerson: readonly string[] = []): Tone =>
  e.ended_at !== null ? 'neutral' : e.kind === 'credential_locked' || e.accounts.some((a) => needsPerson.includes(a)) ? 'bad' : 'warn'

export type Outcome = { kind: 'over' } | { kind: 'person' } | { kind: 'open'; recoversAt: number | null }

/**
 * How it stands: finished, needing a person (an account of it is on the list of accounts that need one), or going on, with the
 * time it is expected to recover when the gateway gave one. The event's own `recovery` only says whether it is over.
 */
export function outcomeOf(e: Pick<PoolEvent, 'ended_at' | 'accounts' | 'recovers_at'>, needsPerson: readonly string[]): Outcome {
  if (e.ended_at !== null) return { kind: 'over' }
  if (e.accounts.some((a) => needsPerson.includes(a))) return { kind: 'person' }
  return { kind: 'open', recoversAt: e.recovers_at === null ? null : Date.parse(e.recovers_at) }
}

export type Reach = { kind: 'none' } | { kind: 'jobs'; jobs: number; calls: number } | { kind: 'calls'; calls: number }

/** The count of what it touched: none, N jobs and M calls, or M calls when no project is named. */
export function reachOf(e: Pick<PoolEvent, 'affected_calls' | 'projects'>): Reach {
  if (e.affected_calls === 0) return { kind: 'none' }
  return e.projects.length > 0 ? { kind: 'jobs', jobs: e.projects.length, calls: e.affected_calls } : { kind: 'calls', calls: e.affected_calls }
}

/** The calls of an event that have ended and that are still going. */
export function callCounts(t: EventTotals): { ended: number; running: number } {
  return { ended: t.absorbed + t.waited + t.unsaved + t.other, running: t.moved + t.still_waiting }
}

export type Address = Record<string, string | number>

/** Every key of the contract's filter, listed once: a key the contract adds makes this fail to build, so the mapping below is revisited. */
const FILTER_KEYS = Object.keys({ event: 1, event_impact: 1, project: 1, policy: 1, code: 1, code_missing: 1, period: 1, segment: 1 } satisfies Record<keyof EventImpactFilter, 1>) as (keyof EventImpactFilter)[]

/** The calls-page address that selects the calls of an impact group: the filter, written in the console's own words. */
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

/** The address of the calls an event touched that have ended, or that are still going. */
export const eventCallsAddress = (id: string, running: boolean): Address => (running ? { event: id, result: 'running' } : { event: id, period: 'all' })

/** The address of the calls like this one: the same event and impact, finished or going. */
export const likeThisAddress = (id: string, impact: EventImpact): Address => ({ event: id, event_impact: impact, ...(RUNNING_IMPACTS.includes(impact) ? { result: 'running' } : { period: 'all' }) })

/** A stretch in which one account took no calls, and the event it belongs to. */
export interface AccountSpan {
  channel: SpanChannel
  from: string
  /** Null while it goes on. */
  to: string | null
  event: PoolEvent
}

/** The spans of one account that touch a window, the newest first, equal starts by event ID: only its own, one that goes on taken to last to the end. */
export function spansOn(events: readonly PoolEvent[], account: string, win: { from: string; to: string }): AccountSpan[] {
  const [from, to] = [Date.parse(win.from), Date.parse(win.to)]
  if (!(to > from)) return []
  return events
    .flatMap((event) => event.account_spans.filter((s) => s.account === account).map((s) => ({ channel: s.channel, from: s.started_at, to: s.ended_at, event })))
    .filter((s) => Date.parse(s.from) <= to && (s.to === null || Date.parse(s.to) >= from))
    .sort((a, b) => Date.parse(b.from) - Date.parse(a.from) || (a.event.id < b.event.id ? 1 : a.event.id > b.event.id ? -1 : 0))
}

/** How many spans of each channel, in the order cooldown, breaker, credential; channels with none are left out. */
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

/** Two answers carry the same thresholds and switches, compared key by key: a copy with the same content is the same. */
export const sameConfig = (a: EventsConfig, b: EventsConfig): boolean => same(a, b)

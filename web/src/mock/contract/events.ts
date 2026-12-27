// The pool events of the development gateway: a fixed set of events, each told by the calls that belong to it.
// A call belongs to an event by the rule of the ledger (its account and model are the event's, and it began
// inside one of that account's spans); its impact follows from how it ended. Every count an event gives is
// counted from those calls, so a list opened from a number holds exactly that many rows.

import type { AdminApi, EventsQuery } from '../../data/api'
import { isEventId } from '../../data/api'
import type { CallEvent, CallRow, EventDetail, EventImpact, EventImpactGroup, EventsAnswer, EventTotals, PoolEvent, SpanChannel } from '../../data/contract'
import { callAnswer, callsAnswer, FIRST_EVENT_MS, ROWS, statsAnswer, windowOf, type RowView } from './calls'
import { at, CONFIG, NOW_MS, nine } from './samples'

const MIN = 60_000
const HOUR = 3_600_000
const DAY = 24 * HOUR

interface SpanSpec {
  account: string
  channel: SpanChannel
  from: number
  to: number | null
}

interface Spec {
  tag: string
  kind: PoolEvent['kind']
  models: string[]
  spans: SpanSpec[]
  recovery: PoolEvent['recovery']
  recoversMs: number | null
  partial?: boolean
  /** A slow-first-token event has no spans: its members are the calls whose first byte took this long. */
  slow?: { account: string; thresholdMs: number }
}

const SPECS: Spec[] = [
  { tag: '01', kind: 'rate_limited', models: ['glm-5.3'], spans: [{ account: 'glm-spare', channel: 'cooldown', from: -25 * MIN, to: null }], recovery: 'open', recoversMs: 13 * MIN },
  { tag: '02', kind: 'credential_locked', models: ['gpt-5.5-codex'], spans: [{ account: 'codex-a', channel: 'credential', from: -3 * HOUR, to: null }], recovery: 'person', recoversMs: null },
  { tag: '03', kind: 'quota_exhausted', models: ['MiniMax-M3'], spans: [{ account: 'minimax-a', channel: 'cooldown', from: -5 * HOUR, to: null }], recovery: 'open', recoversMs: 2 * HOUR },
  { tag: '04', kind: 'upstream_down', models: ['qwen3-coder-plus'], spans: [{ account: 'qwen.backup', channel: 'breaker', from: -20 * MIN, to: null }], recovery: 'open', recoversMs: null },
  { tag: '05', kind: 'upstream_down', models: ['deepseek-v4-pro'], spans: [{ account: 'ds-probe', channel: 'breaker', from: -12 * MIN, to: null }], recovery: 'open', recoversMs: null },
  {
    tag: '06',
    kind: 'upstream_down',
    models: ['deepseek-v4-pro'],
    spans: [
      { account: 'deepseek-b', channel: 'breaker', from: -12 * HOUR, to: -9 * HOUR - 40 * MIN },
      { account: 'ds-mixed', channel: 'breaker', from: -10 * HOUR - 30 * MIN, to: -8 * HOUR - 10 * MIN },
    ],
    recovery: 'over',
    recoversMs: null,
    partial: true,
  },
  { tag: '07', kind: 'slow_first_token', models: ['glm-5.3'], spans: [], recovery: 'over', recoversMs: null, slow: { account: 'glm-main', thresholdMs: 30_000 } },
  { tag: '08', kind: 'upstream_down', models: ['qwen3-coder-plus'], spans: [{ account: 'qwen.backup', channel: 'breaker', from: -3 * DAY, to: -3 * DAY + HOUR }], recovery: 'over', recoversMs: null },
]

const finished = (r: CallRow): boolean => r.ended_at !== null
const startOf = (r: CallRow): number => Date.parse(r.started_at)

/** Whether the call began inside one of the account's spans; an open span lasts to now. */
const inSpan = (spec: Spec, r: CallRow): boolean => spec.spans.some((s) => s.account === r.account && NOW_MS + s.from <= startOf(r) && startOf(r) <= (s.to === null ? NOW_MS : NOW_MS + s.to))

const membersOf = (spec: Spec): CallRow[] =>
  ROWS.filter(finished).filter((r) => {
    if (r.model === null || !spec.models.includes(r.model)) return false
    if (spec.slow) return r.account === spec.slow.account && (FIRST_EVENT_MS[r.id] ?? 0) >= spec.slow.thresholdMs
    return inSpan(spec, r)
  })

const impactOf = (r: CallRow): EventImpact => {
  if (r.outcome === 'success') return (r.blocked_failures ?? 0) > 0 ? 'absorbed' : 'waited'
  return r.outcome === 'exhausted' || r.outcome === 'stalled' || r.outcome === 'deadline_exceeded' ? 'unsaved' : 'other'
}

const idOf = (spec: Spec, startMs: number): string => `ev-${spec.kind}-${String(startMs).padStart(13, '0')}-${'0'.repeat(30)}${spec.tag}`

interface Built {
  event: PoolEvent
  impacts: EventImpactGroup[]
  totals: EventTotals
  members: Map<string, EventImpact>
  partial: boolean
}

function build(spec: Spec): Built {
  const members = membersOf(spec)
  const starts = spec.slow ? members.map(startOf) : spec.spans.map((s) => NOW_MS + s.from)
  const startMs = Math.min(...starts)
  const open = spec.spans.some((s) => s.to === null)
  const endMs = spec.slow ? Math.max(...members.map((r) => Date.parse(r.ended_at ?? r.started_at))) : open ? null : Math.max(...spec.spans.map((s) => NOW_MS + (s.to ?? 0)))
  const id = idOf(spec, startMs)
  const groups = new Map<string, EventImpactGroup>()
  const totals: EventTotals = { absorbed: 0, waited: 0, unsaved: 0, other: 0, moved: 0, still_waiting: 0, affected_calls: members.length }
  const byCall = new Map<string, EventImpact>()
  for (const r of members) {
    const impact = impactOf(r)
    totals[impact]++
    byCall.set(r.id, impact)
    const project = r.project ?? 'none'
    const code = impact === 'unsaved' ? r.code : null
    const policy = r.policy ?? ''
    const key = [project, impact, code ?? '', policy].join('|')
    const hit = groups.get(key)
    if (hit) hit.calls++
    else {
      const filter: EventImpactGroup['filter'] = { event: id, event_impact: impact, project, policy, ...(impact === 'unsaved' ? (code === null ? { code_missing: 'true' as const } : { code }) : {}), period: 'all' }
      groups.set(key, { project, impact, code, policy, calls: 1, filter })
    }
  }
  const named = [...new Set(members.flatMap((r) => (r.project === null ? [] : [r.project])))].sort()
  const event: PoolEvent = {
    id,
    kind: spec.kind,
    started_at: iso(startMs),
    ended_at: endMs === null ? null : iso(endMs),
    accounts: spec.slow ? [spec.slow.account] : [...new Set(spec.spans.map((s) => s.account))],
    models: spec.models,
    account_spans: spec.spans.map((s) => ({ account: s.account, channel: s.channel, started_at: iso(NOW_MS + s.from), ended_at: s.to === null ? null : iso(NOW_MS + s.to) })),
    policies: [...new Set(members.map((r) => r.policy ?? ''))].sort(),
    projects: named,
    affected_calls: members.length,
    recovery: spec.recovery,
    recovers_at: spec.recoversMs === null ? null : at(spec.recoversMs),
  }
  const rank = (g: EventImpactGroup): string => `${g.project === 'none' ? '~' : g.project}|${g.impact}|${g.code ?? ''}|${g.policy}`
  return { event, impacts: [...groups.values()].sort((a, b) => (rank(a) < rank(b) ? -1 : 1)), totals, members: byCall, partial: spec.partial === true }
}

const iso = (ms: number): string => new Date(ms).toISOString().replace('.000Z', 'Z')

const BUILT: Built[] = SPECS.map(build)
const byId = (id: string): Built | undefined => BUILT.find((b) => b.event.id === id)

/** The ids of the sample events by their tag, for tests that name one. */
export const EVENT_IDS = {
  rate: BUILT[0]?.event.id ?? '',
  lock: BUILT[1]?.event.id ?? '',
  quota: BUILT[2]?.event.id ?? '',
  breaker: BUILT[3]?.event.id ?? '',
  probe: BUILT[4]?.event.id ?? '',
  relay: BUILT[5]?.event.id ?? '',
  slow: BUILT[6]?.event.id ?? '',
  old: BUILT[7]?.event.id ?? '',
  gone: `ev-upstream_down-1797400000000-${'0'.repeat(30)}99`,
}

const failure = (code: string, status: number) => ({ code, status })

const endOf = (e: PoolEvent): number => (e.ended_at === null ? NOW_MS : Date.parse(e.ended_at))

export function eventsAnswer(query: EventsQuery): EventsAnswer {
  const q: Record<string, unknown> = { ...query }
  const window = windowOf(q)
  const from = Date.parse(window.from.replace(/(\.\d{3})\d+/, '$1'))
  const to = Date.parse(window.to.replace(/(\.\d{3})\d+/, '$1'))
  const kinds = typeof q.kind === 'string' ? q.kind.split(',') : null
  const hits = BUILT.filter(({ event: e }) => {
    if (Date.parse(e.started_at) >= to || endOf(e) < from) return false
    if (typeof q.account === 'string' && !e.accounts.includes(q.account)) return false
    if (typeof q.model === 'string' && !e.models.some((m) => m.toLowerCase() === String(q.model).toLowerCase())) return false
    if (typeof q.project === 'string' && !(q.project === 'none' ? byId(e.id)?.impacts.some((g) => g.project === 'none') : e.projects.includes(q.project))) return false
    if (typeof q.ongoing === 'boolean' && (e.ended_at === null) !== q.ongoing) return false
    return kinds === null || kinds.includes(e.kind)
  })
  const by = q.sort_by === 'end' ? (e: PoolEvent) => endOf(e) : (e: PoolEvent) => Date.parse(e.started_at)
  const sign = q.order === 'asc' ? 1 : -1
  const sorted = [...hits].sort((a, b) => sign * (by(a.event) - by(b.event) || (a.event.id < b.event.id ? -1 : a.event.id > b.event.id ? 1 : 0)))
  const offset = Number(q.offset ?? 0)
  const limit = Number(q.limit ?? 100)
  const page = sorted.slice(offset, offset + limit)
  return { snapshot_at: nine(0), window, partial: page.some((b) => b.partial), events_config: CONFIG.events, total: sorted.length, offset, limit, events: page.map((b) => b.event) }
}

export function eventDetail(id: string): EventDetail {
  if (!isEventId(id)) throw failure('bad_request', 400)
  const found = byId(id)
  if (!found) throw failure('event_not_found', 404)
  return { snapshot_at: nine(0), window: windowOf({ period: '7d' }), partial: found.partial, events_config: CONFIG.events, event: found.event, impacts: found.impacts, totals: found.totals }
}

/** The events a call belongs to, each with its impact. */
const eventsOf = (callId: string): CallEvent[] => BUILT.flatMap((b) => (b.members.has(callId) ? [{ id: b.event.id, impact: b.members.get(callId) as EventImpact }] : []))

/** The ledger's view of a calls query: `event` and `event_impact` choose rows, and only a query that carries one gives its rows their `events`. */
export function eventView(query: { event?: unknown; event_impact?: unknown }): RowView {
  const event = typeof query.event === 'string' ? query.event : undefined
  const impact = typeof query.event_impact === 'string' ? query.event_impact : undefined
  const conditional = event !== undefined || impact !== undefined
  return {
    keep: (r) => {
      if (!conditional) return true
      const mine = eventsOf(r.id)
      if (event === 'none') return mine.length === 0
      return mine.some((m) => (event === undefined || m.id === event) && (impact === undefined || m.impact === impact))
    },
    decorate: (r) => ({ ...r, events: conditional ? eventsOf(r.id) : null }),
  }
}

/** One call's detail: its events are always computed (a call in flight belongs to none). */
const detailView: RowView = { keep: () => true, decorate: (r) => ({ ...r, events: eventsOf(r.id) }) }

function guard(query: { event?: unknown; event_impact?: unknown }): void {
  if (query.event === 'none' && query.event_impact !== undefined) throw failure('bad_request', 400)
}

export const eventRoutes = {
  events: (query: EventsQuery) => attempt(() => eventsAnswer(query)),
  event: (id: string) => attempt(() => eventDetail(id)),
  calls: (query: Parameters<AdminApi['calls']>[0]) => attempt(() => (guard(query), callsAnswer(query, eventView(query)))),
  callsStats: (query: Parameters<AdminApi['callsStats']>[0]) => attempt(() => (guard(query), statsAnswer(query, eventView(query)))),
  call: (ref: string) => attempt(() => callAnswer(ref, detailView)),
}

function attempt<T>(run: () => T): Promise<T> {
  try {
    return Promise.resolve(run())
  } catch (e) {
    return Promise.reject(e)
  }
}

// The calls page's address and the requests it makes. The address keeps the
// console's own words (old links included); `readCalls` maps it to the
// contract's parameters, and `canonicalCalls` is the one rewrite a page makes
// after it mounts. A key whose value the gateway would refuse stays in the
// address as it is and blocks the requests that depend on it.

import { isEventId } from '../api'
import type { Config } from '../contract'
import { IMPACT_ORDER } from './events'
import { hasSpan, requestWindow, type WindowParams } from './window'

export type Address = Record<string, unknown>
export type Wire = Record<string, string | number | boolean>

/** The projects the configuration names, in order: those with rules of their own and those a key may report. A call can carry another name; the filter then shows the one in the address. */
export const projectNames = (config: Pick<Config, 'projects' | 'keys'>): string[] => [...new Set([...config.projects.map((p) => p.name), ...config.keys.flatMap((k) => k.projects)])].sort((a, b) => a.localeCompare(b))

/** The entries that have a value: a request never carries a key without one. */
const wire = (o: Record<string, string | number | boolean | undefined>): Wire => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined)) as Wire

export const OUTCOMES = ['success', 'request_rejected', 'refused', 'result_invalid', 'exhausted', 'deadline_exceeded', 'stalled', 'internal_error', 'canceled'] as const
export const SEGMENT_WORDS = ['first_try', 'recovered', 'undetermined', 'not_recovered', 'other'] as const
export type SegmentWord = (typeof SEGMENT_WORDS)[number]
export type ResultWord = SegmentWord | 'running'

const TEXT_KEYS = ['reason', 'stop', 'code', 'category', 'mark', 'admission', 'skip_reason', 'account', 'adapter', 'model', 'candidate_model', 'project', 'declared_project', 'key_id', 'policy', 'call_kind', 'protocol', 'ingress', 'session'] as const
const FLAG_KEYS = ['stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'code_missing'] as const
const ENUMS: Record<string, readonly string[]> = { outcome: OUTCOMES, policy_source: ['header', 'model', 'standard', 'project'], deadline_source: ['header', 'policy', 'kind', 'project'] }
export const LIST_SORTS = ['start', 'end', 'duration', 'attempts', 'status', 'project', 'model'] as const
export const RUNNING_SORTS = ['start', 'duration', 'attempts', 'project', 'model'] as const
const PHASES = ['queued', 'waiting', 'attempting', 'in_flight'] as const
/** The keys a running call can never match (it has no end yet). */
const ENDED_ONLY = ['outcome', 'reason', 'code', 'code_missing', 'stop', 'status'] as const
const LEGACY_RESULT: Record<string, ResultWord | undefined> = { absorbed: 'recovered', unsaved: 'not_recovered', unanswered: 'not_recovered' }

export const PAGE_SIZE = 100
/** Far past any ledger, and small enough that the row offset stays an exact integer. */
const MAX_PAGE = 1_000_000_000_000

const str = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : typeof v === 'number' && Number.isFinite(v) ? String(v) : undefined)
const flagOn = (v: unknown): boolean => v === true || v === 1 || v === '1' || v === 'true'
const isWord = <T extends string>(v: unknown, words: readonly T[]): v is T => typeof v === 'string' && (words as readonly string[]).includes(v)

export type Blocked = { kind: 'call_id' | 'filter' | 'window'; key: string }

export interface CallsRead {
  /** The filters, in contract names (no window, segment, phase, sort). */
  filters: Wire
  result: ResultWord | undefined
  phase: string | undefined
  sortBy: string | undefined
  order: 'asc' | undefined
  page: number
  window: ReturnType<typeof requestWindow>
  blocked: Blocked | null
  /** Keys kept verbatim because their value is refused locally. */
  kept: Address
}

/**
 * The address read into the contract's words. Aliases: a contract word wins
 * over its old name when both are present, the old one is read only when the
 * contract word is missing or empty.
 */
export function readCalls(a: Address, now: number): CallsRead {
  const filters: Wire = {}
  const kept: Address = {}
  let blocked: Blocked | null = null
  const block = (b: Blocked, key: string, value: unknown): void => {
    kept[key] = value
    blocked ??= b
  }
  for (const key of TEXT_KEYS) {
    const v = str(a[key])
    if (v !== undefined) filters[key] = v
  }
  const alias = (to: string, from: string): void => {
    const v = str(a[from])
    if (filters[to] === undefined && v !== undefined) filters[to] = v
  }
  alias('key_id', 'key')
  alias('policy', 'mode')
  alias('declared_project', 'declared')
  if (filters.project === undefined && flagOn(a.noProject)) filters.project = 'none'
  for (const key of FLAG_KEYS) if (flagOn(a[key])) filters[key] = true
  if (filters.code_missing === true) delete filters.code
  for (const [key, words] of Object.entries(ENUMS)) {
    const v = a[key]
    if (v === undefined || v === '') continue
    if (isWord(v, words)) filters[key] = v
    else block({ kind: 'filter', key }, key, v)
  }
  const end = str(a.end)
  if (end !== undefined && filters.outcome === undefined && !('outcome' in kept)) {
    if ((end === 'no_sources' || end === 'retry_exhausted') && filters.reason === undefined) filters.reason = end
    else if (isWord(end, OUTCOMES)) filters.outcome = end
  }
  for (const key of ['status', 'upstream_status']) {
    const v = a[key]
    if (v === undefined || v === '') continue
    if (typeof v === 'number' && Number.isInteger(v) && v >= 100 && v <= 599) filters[key] = v
    else block({ kind: 'filter', key }, key, v)
  }
  const event = a.event
  if (event !== undefined && event !== '') {
    if (typeof event === 'string' && (event === 'none' || isEventId(event))) filters.event = event
    else block({ kind: 'filter', key: 'event' }, 'event', event)
  }
  const impact = a.event_impact
  if (impact !== undefined && impact !== '') {
    if (isWord(impact, IMPACT_ORDER)) filters.event_impact = impact
    else block({ kind: 'filter', key: 'event_impact' }, 'event_impact', impact)
  }
  if (filters.event === 'none' && filters.event_impact !== undefined) {
    blocked ??= { kind: 'filter', key: 'event_impact' }
    kept.event = 'none'
    kept.event_impact = filters.event_impact
    delete filters.event
    delete filters.event_impact
  }
  if (a.call_id !== undefined && a.call_id !== '') {
    const id = String(a.call_id)
    if (/^[0-9]{1,32}$/.test(id)) filters.call_id = id
    else block({ kind: 'call_id', key: 'call_id' }, 'call_id', a.call_id)
  }
  const raw = str(a.result) ?? (str(a.state) === 'in_flight' ? 'running' : undefined)
  const result: ResultWord | undefined = raw === undefined ? undefined : (Object.hasOwn(LEGACY_RESULT, raw) ? LEGACY_RESULT[raw] : (isWord(raw, [...SEGMENT_WORDS, 'running'] as const) ? raw : undefined))
  const phase = str(a.phase)
  if (phase !== undefined && !isWord(phase, PHASES)) block({ kind: 'filter', key: 'phase' }, 'phase', a.phase)
  const keys = { period: a.period, from: a.from, to: a.to, range: a.range }
  const window = a.period === 'all' && !hasSpan(keys) ? ({ ok: true, params: { period: 'all' } } as const) : requestWindow(keys, now)
  if (!window.ok) {
    block({ kind: 'window', key: 'from' }, 'from', a.from)
    kept.to = a.to
  }
  const sortRaw = str(a.sort_by) ?? (str(a.sort) === 'duration' ? 'duration' : undefined)
  const page = typeof a.page === 'number' && a.page > 1 ? Math.min(Math.floor(a.page), MAX_PAGE) : 1
  return {
    filters,
    result,
    phase: phase !== undefined && isWord(phase, PHASES) ? phase : undefined,
    sortBy: sortRaw,
    order: a.order === 'asc' ? 'asc' : undefined,
    page,
    window,
    blocked,
    kept,
  }
}

const windowOf = (r: CallsRead): WindowParams => (r.window.ok ? r.window.params : { period: '7d' })
const without = (f: Wire, keys: readonly string[]): Wire => Object.fromEntries(Object.entries(f).filter(([k]) => !keys.includes(k)))

/** The address as the page writes it back: contract words, defaults left out, refused keys untouched. Applying it twice changes nothing. */
export function canonicalCalls(a: Address, now: number, keep: readonly string[] = ['tab', 'ev']): Address {
  const r = readCalls(a, now)
  const out: Address = { ...r.kept }
  for (const [k, v] of Object.entries(r.filters)) out[k] = v
  if (r.result !== undefined) out.result = r.result
  if (r.phase !== undefined && r.result === 'running') out.phase = r.phase
  if (r.window.ok && 'start_time' in r.window.params) {
    out.from = a.from
    out.to = a.to
  } else if (r.window.ok && 'period' in r.window.params && r.window.params.period === 'last:24h') out.period = '24h'
  else if (r.window.ok && 'period' in r.window.params && r.window.params.period === 'all') out.period = 'all'
  const sorts = r.result === 'running' ? RUNNING_SORTS : LIST_SORTS
  if (r.sortBy !== undefined && r.sortBy !== 'start' && isWord(r.sortBy, sorts)) out.sort_by = r.sortBy
  if (r.order !== undefined) out.order = r.order
  if (r.page > 1) out.page = r.page
  if (flagOn(a.group)) out.group = 1
  for (const k of keep) if (a[k] !== undefined) out[k] = a[k]
  return out
}

/** Both addresses say the same thing: key by key, no key on one side only. */
export function sameAddress(a: Address, b: Address): boolean {
  const ka = Object.keys(a).filter((k) => a[k] !== undefined)
  const kb = Object.keys(b).filter((k) => b[k] !== undefined)
  return ka.length === kb.length && ka.every((k) => a[k] === b[k])
}

/** A sort other than the default (start, newest first); a running list takes fewer sorts, and one it cannot sort by falls back to start. */
const sortFor = (r: CallsRead, allowed: readonly string[]): Wire => {
  const by = r.sortBy
  const ok = by !== undefined && by !== 'start' && isWord(by, allowed)
  return { ...(ok ? { sort_by: by } : {}), ...(r.order ? { order: r.order } : {}) }
}

/** The sort a list is really asked for: one the list knows, or the start. */
export function sortOf(a: Address, now: number): (typeof LIST_SORTS)[number] {
  const r = readCalls(a, now)
  const allowed: readonly string[] = r.result === 'running' ? RUNNING_SORTS : LIST_SORTS
  return r.sortBy !== undefined && allowed.includes(r.sortBy) ? (r.sortBy as (typeof LIST_SORTS)[number]) : 'start'
}

export interface CallsPlan {
  /** What blocks every request, if anything. */
  blocked: Blocked | null
  /** The rows: finished calls, or running ones when the result is "running". */
  list: Wire | null
  running: boolean
  /** The running count: never windowed, never filtered by the end-only keys. */
  runningCount: Wire | null
  /** Title counts (outcome dropped). */
  tiles: Wire | null
  /** Volume chart (follows every filter); hidden for running. */
  chart: Wire | null
  /** Not-recovered calls grouped by code. */
  groups: Wire | null
}

/** The five request classes of the page, each with the keys it may carry. */
export function planCalls(a: Address, now: number): CallsPlan {
  const r = readCalls(a, now)
  const none: CallsPlan = { blocked: r.blocked, list: null, running: false, runningCount: null, tiles: null, chart: null, groups: null }
  if (r.blocked) return none
  const running = r.result === 'running'
  const win = windowOf(r)
  const segment = r.result !== undefined && r.result !== 'running' ? { segment: r.result } : {}
  const offset = r.page > 1 ? { offset: (r.page - 1) * PAGE_SIZE } : {}
  const base: CallsPlan = { ...none, running, runningCount: { segment: 'running', limit: 1, ...without(r.filters, ENDED_ONLY) } }
  if (running) {
    return { ...base, list: wire({ segment: 'running', ...r.filters, phase: r.phase, ...sortFor(r, RUNNING_SORTS), ...offset, limit: PAGE_SIZE }), tiles: wire({ ...without(r.filters, ['outcome']), ...win }) }
  }
  const group = without(r.filters, ['outcome', 'code', 'code_missing', 'status'])
  return {
    ...base,
    list: wire({ ...r.filters, ...win, ...segment, ...sortFor(r, LIST_SORTS), ...offset, limit: PAGE_SIZE }),
    tiles: wire({ ...without(r.filters, ['outcome']), ...win }),
    chart: wire({ ...r.filters, ...win, ...segment }),
    groups: r.filters.outcome === 'refused' ? null : wire({ ...group, ...win, segment: 'not_recovered', dimension: 'code' }),
  }
}

// ---------------------------------------------------------------------------
// The title tiles

export type Tile = 'all' | 'first_try' | 'recovered' | 'undetermined' | 'not_recovered' | 'refused' | 'running'
export const TILES: readonly Tile[] = ['all', 'first_try', 'recovered', 'undetermined', 'not_recovered', 'refused', 'running']

/** The tile lit by an address: the title slot is `result` plus `outcome`. */
export function tileOf(a: Address, now: number): Tile | null {
  const r = readCalls(a, now)
  const outcome = r.filters.outcome
  if (r.result === undefined) return outcome === undefined ? 'all' : outcome === 'refused' ? 'refused' : null
  if (outcome !== undefined) return null
  return r.result === 'other' ? null : r.result === 'running' ? 'running' : r.result
}

/** What a click writes: the whole slot is reset to the tile's value; filters outside the slot stay. */
export function tilePatch(tile: Tile): Address {
  const reset: Address = { result: undefined, outcome: undefined, end: undefined, page: undefined, phase: undefined }
  if (tile === 'all') return reset
  if (tile === 'refused') return { ...reset, outcome: 'refused' }
  if (tile === 'running') return { ...reset, result: 'running', reason: undefined, code: undefined, code_missing: undefined, stop: undefined, status: undefined }
  return { ...reset, result: tile }
}

/** The outcomes that share one count, "其他结局": its menu tells them apart. */
export const REST_OUTCOMES = ['canceled', 'request_rejected', 'result_invalid', 'internal_error'] as const
export type RestOutcome = (typeof REST_OUTCOMES)[number]

/** The one of them the list is narrowed to, and to nothing else in the slot. */
export function restOf(a: Address, now: number): RestOutcome | null {
  const { result, filters } = readCalls(a, now)
  return result === undefined && isWord(filters.outcome, REST_OUTCOMES) ? filters.outcome : null
}

/** What choosing one of them writes: the slot like a tile's, without the code of another outcome and out of the reason view. */
export const restPatch = (outcome: RestOutcome): Address => ({ ...tilePatch('all'), outcome, code: undefined, code_missing: undefined, group: undefined })

// ---------------------------------------------------------------------------
// Reason groups

export interface Grouped<T> {
  top: T[]
  rest: T[]
}

/** Most calls first, equal counts by key; the first five stand, the rest fold. */
export function topGroups<T extends { key: string | null; calls: number }>(groups: readonly T[], size = 5): Grouped<T> {
  const sorted = [...groups].sort((x, y) => y.calls - x.calls || (x.key ?? '').localeCompare(y.key ?? '', 'en'))
  return { top: sorted.slice(0, size), rest: sorted.slice(size) }
}

import type { CallDetail, CallsQuery, StatsQuery } from '../../data/api'
import type { AccountRow, CallAttemptRecord, CallPathItem, CallSummaries, CallRow, CallsAnswer, CallsStatsView, CallsWindow, Pricing, RateFields, StatsBucket, StatsMetrics } from '../../data/contract'
import { firstBucketStart, nineOf } from '../../data/views/stats'
import type { OverrideStore } from './overrides'
import { NOW_MS, nine } from './samples'

const MIN = 60_000
const HOUR = 3_600_000
const DAY = 24 * HOUR
const PROCESS = nine(-DAY - 7 * HOUR)
type Segment = NonNullable<CallRow['segment']>

export const PRICING_OFF: RateFields = { currency: null, display_currency: null, display_rate: null, display_rate_source: null, display_rate_at: null, display_rate_stale: null }

export type AttemptBill = Pick<CallAttemptRecord, 'usage' | 'cost_micros' | 'list_cost_micros' | 'price_source'>
export interface PricingBook {
  rates: RateFields
  price: (row: CallRow) => CallRow
  attempts: (row: CallRow) => AttemptBill[]
  version: (row: CallRow) => string | null
  answer: (accounts: readonly AccountRow[]) => Pricing
  overrides: OverrideStore
}

export const NO_MONEY = { cost_micros: null, list_cost_micros: null, failed_cost_micros: null, blocked_cost_micros: null, unpriced_calls: null, list_unpriced_calls: null, cost_missing_calls: null }

const recordMissing = (r: CallRow): boolean => r.ended_at !== null && r.pricing_status === null
const plus = (rows: readonly CallRow[], key: 'cost_micros' | 'list_cost_micros' | 'failed_cost_micros' | 'blocked_cost_micros'): number | null => {
  const known = rows.flatMap((r) => (r[key] === null ? [] : [r[key]]))
  return known.length === 0 ? null : known.reduce((a, b) => a + b, 0)
}
const moneyOf = (rows: readonly CallRow[], book: PricingBook | undefined): Pick<StatsMetrics, keyof typeof NO_MONEY> =>
  book === undefined
    ? NO_MONEY
    : {
        cost_micros: plus(rows, 'cost_micros'),
        list_cost_micros: plus(rows, 'list_cost_micros'),
        failed_cost_micros: plus(rows, 'failed_cost_micros'),
        blocked_cost_micros: plus(rows, 'blocked_cost_micros'),
        unpriced_calls: rows.filter((r) => r.pricing_status === 'unpriced').length,
        list_unpriced_calls: rows.filter((r) => r.list_unpriced === true).length,
        cost_missing_calls: rows.filter(recordMissing).length,
      }

const eitherWay = (v: unknown): boolean | undefined => (v === true || v === 'true' ? true : v === false || v === 'false' ? false : undefined)

function pricingFilter(q: Record<string, unknown>, book: PricingBook | undefined): (r: CallRow) => boolean {
  const byMoney = q.sort_by === 'cost' || q.sort_by === 'list_cost'
  const missing = eitherWay(q.cost_missing)
  const unpriced = eitherWay(q.list_unpriced)
  if (byMoney && q.segment === 'running') throw { code: 'bad_request', status: 400 }
  if (q.pricing_status === undefined && missing === undefined && unpriced === undefined && !byMoney) return () => true
  if (book === undefined) throw { code: 'pricing_unavailable', status: 503 }
  return (r) =>
    (q.pricing_status === undefined || r.pricing_status === q.pricing_status) && (missing === undefined || (r.ended_at !== null && recordMissing(r) === missing)) && (unpriced === undefined || r.list_unpriced === unpriced)
}

interface Kind {
  segment: Segment | null
  outcome: CallRow['outcome']
  reason: CallRow['reason']
  code: string | null
  stop: CallRow['stop']
  status: number | null
}
const KINDS: Kind[] = [
  ...Array.from({ length: 6 }, (): Kind => ({ segment: 'first_try', outcome: 'success', reason: null, code: null, stop: 'answered', status: 200 })),
  { segment: 'recovered', outcome: 'success', reason: null, code: null, stop: 'answered', status: 200 },
  { segment: 'not_recovered', outcome: 'exhausted', reason: 'retry_exhausted', code: 'retry_exhausted', stop: 'retry_budget', status: 504 },
  { segment: 'other', outcome: 'refused', reason: null, code: 'project_not_allowed', stop: 'refused', status: 403 },
  { segment: 'undetermined', outcome: 'success', reason: null, code: null, stop: 'answered', status: 200 },
]

const iso = (ms: number): string => new Date(ms).toISOString()

type Usage = CallRow['usage']
type Source = Usage[string]['source']
const token = (value: number, source: Source = 'measured') => ({ value, unit: 'token', source })
const UNREPORTED = token(0, 'unavailable')

export function chatUsage(i: number): Usage {
  const input = 800 + i * 137
  const output = 120 + i * 41
  switch (i % 8) {
    case 1:
      return { input_tokens: token(591), output_tokens: token(0), cache_read_tokens: UNREPORTED, cache_write_tokens: UNREPORTED }
    case 2:
      return { input_tokens: token(input, 'estimated'), output_tokens: token(output, 'estimated'), cache_read_tokens: UNREPORTED, cache_write_tokens: UNREPORTED }
    case 3:
      return { input_tokens: UNREPORTED, output_tokens: UNREPORTED, cache_read_tokens: UNREPORTED, cache_write_tokens: UNREPORTED }
    case 4:
      return { input_tokens: token(input), output_tokens: UNREPORTED, cache_read_tokens: token(2_048), cache_write_tokens: UNREPORTED }
    case 5:
      return {}
    case 6:
      return { input_tokens: token(input), output_tokens: token(output), cache_read_tokens: token(0), cache_write_tokens: token(1_024), audio_seconds: { value: 12.5, unit: 'second', source: 'measured' } }
    default:
      return { input_tokens: token(input), output_tokens: token(output), cache_read_tokens: token(6_144 + i * 512), cache_write_tokens: UNREPORTED }
  }
}

const RANK: Record<Source, number> = { unavailable: 0, measured: 1, estimated: 2 }
export function addUsage(all: readonly Usage[]): Usage {
  const out: Usage = {}
  for (const usage of all) {
    for (const [name, u] of Object.entries(usage)) {
      const have = out[name]
      out[name] = have ? { value: have.value + u.value, unit: have.unit === u.unit ? have.unit : null, source: RANK[u.source] > RANK[have.source] ? u.source : have.source } : { ...u }
    }
  }
  return out
}

const MADE: Record<number, { account: string; model?: string; policy?: string; duration?: number }> = {
  0: { account: 'glm-spare' },
  1: { account: 'minimax-a', model: 'MiniMax-M3' },
  5: { account: 'ds-mixed', model: 'deepseek-v4-pro' },
  6: { account: 'deepseek-b', model: 'deepseek-v4-pro' },
  7: { account: 'deepseek-b', model: 'deepseek-v4-pro', policy: 'online' },
  12: { account: 'glm-main', duration: 31_400 },
}
export const FIRST_EVENT_MS: Record<string, number> = { '100012': 31_000 }

function rowOf(i: number): CallRow {
  const running = i >= 80
  const kind: Kind = running ? { segment: null, outcome: null, reason: null, code: null, stop: null, status: null } : KINDS[i % KINDS.length]
  const refused = kind.outcome === 'refused'
  const started = NOW_MS - (running ? 20 + i * 3 : 10 + i * 100) * MIN
  const made = MADE[i]
  const duration = running ? 90_000 : (made?.duration ?? 1_200 + (i % 7) * 900)
  const account = made?.account ?? (i % 3 === 0 ? 'minimax-main' : 'glm-main')
  const model = made?.model ?? (i % 4 === 1 ? 'MiniMax-M3' : 'glm-5.3')
  const failed = kind.segment === 'recovered' ? 1 : kind.segment === 'not_recovered' ? 4 : 0
  const step = { kind: 'attempt' as const, from: iso(started), to: iso(started), account, model: made ? model : 'glm-5.3', effect: null, marks: [] }
  const path: CallPathItem[] = refused
    ? []
    : [
        ...(failed > 0 ? [{ ...step, count: failed, status: 504, category: 'transient' as const, next: 'next_candidate' as const }] : []),
        { ...step, count: 1, status: kind.status, category: kind.segment === 'not_recovered' ? ('transient' as const) : null, next: kind.segment === null ? null : kind.segment === 'not_recovered' ? ('ended' as const) : ('answered' as const) },
      ]
  return {
    id: String(100_000 + i),
    process_start: PROCESS,
    started_at: iso(started),
    ended_at: running ? null : iso(started + duration),
    project: refused ? null : i % 4 === 3 ? null : i % 2 === 0 ? 'alpha' : 'beta',
    declared_project: refused ? (i % 2 === 0 ? 'ghost' : null) : null,
    key_id: refused ? null : i % 2 === 0 ? 'team-a' : 'team-b',
    session: null,
    call_kind: 'chat',
    protocol: 'chat',
    ingress: 'openai-chat',
    stream: i % 5 === 0,
    cache_hit: false,
    direct_key: false,
    model,
    served_model: refused ? null : model,
    policy: made?.policy ?? 'standard',
    policy_source: 'standard',
    deadline_s: 300,
    deadline_source: 'policy',
    outcome: kind.outcome,
    reason: kind.reason,
    code: kind.code,
    stop: kind.stop,
    status: kind.status,
    segment: kind.segment,
    attempts: failed + 1,
    failed_attempts: failed,
    blocked_failures: running ? null : kind.segment === 'recovered' ? 1 : 0,
    switches: kind.segment === 'recovered' ? 1 : 0,
    queued_ms: i % 9 === 4 ? 1_500 : 0,
    waited_ms: i % 9 === 4 ? 1_500 : 0,
    duration_ms: duration,
    usage: kind.outcome === 'success' ? chatUsage(i) : {},
    cost_micros: null,
    list_cost_micros: null,
    failed_cost_micros: null,
    blocked_cost_micros: null,
    pricing_status: null,
    list_unpriced: null,
    attempt_path: path,
    account: refused ? null : account,
    events: null,
    phase: running ? (i === 80 ? 'queued' : i === 81 ? 'waiting' : 'attempting') : null,
    stage: running && i === 80 ? 'admission' : null,
    phase_ms: running ? 4_000 : null,
    next_attempt_at: null,
    last_failure: null,
  }
}

export const ROWS: CallRow[] = Array.from({ length: 83 }, (_, i) => rowOf(i))

const matches = (r: CallRow, q: Record<string, unknown>): boolean => {
  const text = (k: keyof CallRow, v: unknown): boolean => v === undefined || (v === 'none' ? r[k] === null : r[k] === v)
  return (
    text('project', q.project) &&
    text('declared_project', q.declared_project) &&
    text('key_id', q.key_id) &&
    text('account', q.account) &&
    text('model', q.model) &&
    text('outcome', q.outcome) &&
    text('reason', q.reason) &&
    text('code', q.code) &&
    text('policy', q.policy) &&
    (!(q.code_missing === true || q.code_missing === 'true') || r.code === null) &&
    (q.call_id === undefined || r.id === q.call_id) &&
    (q.queued !== true || r.queued_ms > 0) &&
    (q.switched !== true || r.switches > 0) &&
    (q.waited !== true || r.waited_ms > 0)
  )
}

const EARLIEST = Math.min(...ROWS.filter((r) => r.ended_at !== null).map((r) => Date.parse(r.started_at)))

export function windowOf(q: Record<string, unknown>): CallsWindow {
  const period = q.period === 'last:24h' ? 'last:24h' : q.period === 'all' ? 'all' : '7d'
  const to = typeof q.end_time === 'string' ? Date.parse(q.end_time) : NOW_MS
  const from = typeof q.start_time === 'string' ? Date.parse(q.start_time) : period === 'all' ? EARLIEST : to - (period === 'last:24h' ? DAY : 7 * DAY)
  return { from: nineOf(from), to: nineOf(to), requested_from: null, period: typeof q.start_time === 'string' ? null : period, clipped: false }
}

const inWindow = (r: CallRow, w: CallsWindow): boolean => nineOf(Date.parse(r.started_at)) >= w.from && nineOf(Date.parse(r.started_at)) < w.to

export interface RowView {
  keep: (r: CallRow) => boolean
  decorate: (r: CallRow) => CallRow
}
const PLAIN: RowView = { keep: () => true, decorate: (r) => r }

function select(q: Record<string, unknown>, view: RowView, book: PricingBook | undefined): { rows: CallRow[]; window: CallsWindow } {
  const window = windowOf(q)
  const running = q.segment === 'running'
  const asked = pricingFilter(q, book)
  const rows = ROWS.filter((r) => (running ? r.ended_at === null && (q.phase === undefined || (q.phase === 'in_flight' ? r.phase !== 'queued' : r.phase === q.phase)) : r.ended_at !== null && inWindow(r, window) && (q.segment === undefined || r.segment === q.segment)) && matches(r, q) && view.keep(r))
    .map((r) => (book ? book.price(r) : r))
    .filter(asked)
    .map(view.decorate)
  return { rows, window }
}

function byMoney(key: 'cost_micros' | 'list_cost_micros', order: unknown): (a: CallRow, b: CallRow) => number {
  const sign = order === 'asc' ? 1 : -1
  return (a, b) => Number(a[key] === null) - Number(b[key] === null) || sign * ((a[key] ?? 0) - (b[key] ?? 0) || (a.id < b.id ? -1 : 1))
}

export function callsAnswer(query: CallsQuery, view: RowView = PLAIN, book?: PricingBook): CallsAnswer {
  const q: Record<string, unknown> = { ...query }
  const { rows, window } = select(q, view, book)
  const sorted = [...rows].sort(q.sort_by === 'cost' || q.sort_by === 'list_cost' ? byMoney(`${q.sort_by}_micros`, q.order) : (a, b) => (a.started_at < b.started_at ? 1 : -1))
  const offset = Number(q.offset ?? 0)
  const limit = Number(q.limit ?? 100)
  return { snapshot_at: nine(0), ...(book?.rates ?? PRICING_OFF), window, total: rows.length, offset, limit, rows: sorted.slice(offset, offset + limit) }
}

const zero = (): StatsBucket['segments'] => ({ first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 })

function metrics(rows: CallRow[], book: PricingBook | undefined): StatsMetrics {
  const m: StatsMetrics = {
    calls: rows.length,
    segments: zero(),
    outcomes: {},
    codes: {},
    attempts: 0,
    failed_attempts: 0,
    blocked_failures: 0,
    blocked_by_category: {},
    switches: 0,
    switched_calls: 0,
    queued_calls: 0,
    waited_calls: 0,
    call_hours: rows.reduce((n, r) => n + r.duration_ms / HOUR, 0),
    sessions: 0,
    usage: addUsage(rows.map((r) => r.usage)),
    ...moneyOf(rows, book),
    waits: {},
    waits_partial: false,
    last_call_at: rows.length > 0 ? rows.map((r) => r.started_at).sort().at(-1) ?? null : null,
  }
  for (const r of rows) {
    if (r.segment) m.segments[r.segment]++
    if (r.outcome) m.outcomes[r.outcome] = (m.outcomes[r.outcome] ?? 0) + 1
    if (r.code) m.codes[r.code] = (m.codes[r.code] ?? 0) + 1
    m.attempts += r.attempts
    m.failed_attempts += r.failed_attempts
    m.blocked_failures += r.blocked_failures ?? 0
    m.switches += r.switches
    if (r.switches > 0) m.switched_calls++
    if (r.queued_ms > 0) m.queued_calls++
    if (r.waited_ms > 0) m.waited_calls++
  }
  return m
}

function bucketsOf(rows: CallRow[], window: CallsWindow, ms: number): StatsBucket[] {
  const first = firstBucketStart(Date.parse(window.from), ms)
  const out = new Map<number, StatsBucket>()
  for (const r of rows) {
    const at = Math.floor((Date.parse(r.started_at) - first) / ms) * ms + first
    const b = out.get(at) ?? { from: nineOf(at), to: nineOf(at + ms), calls: 0, segments: zero(), cost_micros: null, list_cost_micros: null }
    b.calls++
    if (r.cost_micros !== null) b.cost_micros = (b.cost_micros ?? 0) + r.cost_micros
    if (r.list_cost_micros !== null) b.list_cost_micros = (b.list_cost_micros ?? 0) + r.list_cost_micros
    if (r.segment) b.segments[r.segment]++
    out.set(at, b)
  }
  return [...out.entries()].sort(([a], [b]) => a - b).map(([, b]) => b)
}

const keyOf = (r: CallRow, dimension: string): string | null => {
  if (dimension === 'project') return r.project ?? 'none'
  if (dimension === 'declared_project') return r.declared_project ?? 'none'
  if (dimension === 'model') return r.model
  if (dimension === 'key_id') return r.key_id
  if (dimension === 'code') return r.code
  if (dimension === 'outcome') return r.outcome
  return r.account
}

export function statsAnswer(query: StatsQuery, view: RowView = PLAIN, book?: PricingBook): CallsStatsView {
  const q: Record<string, unknown> = { ...query }
  const { rows, window } = select({ ...q, segment: q.segment }, view, book)
  const bucketMs = q.period === 'last:24h' ? HOUR : DAY
  const total = { ...metrics(rows, book), waits: {} }
  const dimension = typeof q.dimension === 'string' ? q.dimension : null
  const groups = dimension === null ? undefined : [...new Set(rows.map((r) => keyOf(r, dimension)))].map((key) => {
    const part = rows.filter((r) => keyOf(r, dimension) === key)
    return { ...metrics(part, book), key, buckets: bucketsOf(part, window, bucketMs) }
  })
  return { snapshot_at: nine(0), ...(book?.rates ?? PRICING_OFF), window, bucket_ms: bucketMs, total, ...(groups ? { groups } : {}), buckets: bucketsOf(rows, window, bucketMs) }
}

export function callAnswer(ref: string, view: RowView = PLAIN, book?: PricingBook): CallDetail {
  const [id, process] = ref.split('@')
  const found = ROWS.find((r) => r.id === id)
  if (!found || (process !== undefined && process !== found.process_start)) throw { code: 'call_not_found', status: 404 }
  const row = view.decorate(book ? book.price(found) : found)
  const bills = book?.attempts(found)
  const failed = row.failed_attempts
  const start = row.started_at
  return {
    ...row,
    snapshot_at: nine(0),
    ...(book?.rates ?? PRICING_OFF),
    price_version: book?.version(row) ?? null,
    message: null,
    upstream_error_body: failed > 0 ? true : null,
    sent_headers: null,
    released_at: null,
    keepalives: null,
    retry_after_s: null,
    attempt_records: Array.from({ length: row.attempts }, (_, seq) => ({
      seq: seq + 1,
      round: 1,
      continues: 0,
      reasks: 0,
      sub: false,
      sent: true,
      probe: false,
      account: row.account,
      adapter: 'openai-compat',
      model: row.model,
      upstream_model: row.served_model,
      admission: 'immediate' as const,
      stop_reason: null,
      category: seq < failed || row.segment === 'not_recovered' ? ('transient' as const) : null,
      breaker: null,
      judge: null,
      status: seq < failed ? 504 : row.status,
      start,
      end: row.ended_at === null ? null : seq < failed ? ('failure' as const) : row.outcome === 'success' ? ('success' as const) : ('stopped' as const),
      next: row.ended_at === null ? null : seq < failed ? ('next_candidate' as const) : ('answered' as const),
      marks: [],
      cooled: null,
      ...(bills?.[seq] ?? { usage: seq < failed ? {} : row.usage, cost_micros: null, list_cost_micros: null, price_source: null }),
      admission_wait_ms: 0,
      first_event_ms: row.ended_at === null ? null : (FIRST_EVENT_MS[row.id] ?? 600),
      generation_ms: 400,
      error: seq < failed ? 'upstream timed out after 60s' : null,
      request_id: null,
    })),
    waits: row.queued_ms > 0 ? [{ stage: 'admission', account: row.account, seq: 1, start, duration_ms: row.queued_ms }] : [],
    skips: [],
    omitted_attempts: null,
    omitted_waits: null,
    omitted_skips: null,
    detail_available: true,
    stats: row.ended_at === null ? null : { failed_attempts: failed, blocked_failures: row.blocked_failures, switches: row.switches, queued_ms: row.queued_ms, waited_ms: row.waited_ms },
    summaries: row.attempts >= 3 ? summariesOf(row, start) : null,
  }
}

function summariesOf(row: CallRow, at: string): CallSummaries {
  const bucket = { account: row.account, adapter: 'openai-compat', model: row.model, category: 'transient' as const, admission: 'immediate' as const, end: 'failure' as const, stop_reason: null, marks: [], status: 504, count: row.failed_attempts, first_seq: 1, last_seq: row.failed_attempts, first_at: at, last_at: at, truncated: false }
  return {
    attempts: { buckets: [bucket], overflow: { count: 0, failed: 0, first_at: null, last_at: null }, triggers: [], trigger_overflow: 0, slowest: [], slowest_overflow: 0, slowest_dropped_max_ns: 0, watchdog: [], watchdog_overflow: 0 },
    skips: { buckets: [{ round: 1, account: row.account, reason: 'cooling', cause: null, count: 2, until_min: null, until_max: null, truncated: false }], overflow: { count: 0, until_min: null, until_max: null } },
    waits: { buckets: [{ stage: 'admission', account: row.account, count: 1, total_ns: 1_500_000_000, max_ns: 1_500_000_000, first_at: at, last_at: at, truncated: false }], overflow: { stages: [] } },
  }
}

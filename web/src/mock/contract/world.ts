import type { AdminApi } from '../../data/api'
import type { AccountDetailView, AccountFileView, AccountRow, AdminToken, CallsStatsView, Discovery, OpenObject, Quota, Reload, StatsBucket, StatsMetrics } from '../../data/contract'
import { firstBucketStart, nineOf } from '../../data/views/stats'
import { budgetRoutes, type BudgetsMode } from './budgets'
import { addUsage, chatUsage, NO_MONEY, PRICING_OFF } from './calls'
import { eventRoutes } from './events'
import { liveWorld, type LiveWorld } from './live'
import { pricingBook, type PricingMode, type RateMode } from './pricing'
import { SOURCE_TAGS, teamRoutes } from './team'
import { at, CAPABILITIES, CONFIG, NOW_MS, nine, PLUGINS, PRESETS, withBudgets, withoutLedger, withPricing } from './samples'

interface Spec {
  id: string
  adapter: string
  preset: string | null
  models: string[]
  auto?: boolean
  state?: AccountRow['state']
  reason?: AccountRow['state_reason']
  needs?: boolean
  locked?: boolean
  recoverMs?: number
  quota?: Quota['windows']
  balances?: NonNullable<Quota['balances']>
  max?: number
  active?: number
  canRestore?: boolean
  discovery?: Discovery | null
  file?: AccountFileView | null
  fileStatus?: AccountDetailView['file_status']
  proxy?: boolean
}

const win = (name: string, used: number, resetMs: number, span: number | null) => ({ name, used_percent: used, resets_at: at(resetMs), span_seconds: span })
const MIN = 60_000

const SPECS: Spec[] = [
  { id: 'glm-main', adapter: 'openai-compat', preset: 'glm-coding', models: ['glm-5.3'], max: 6, active: 3, quota: [win('5h', 42, 3 * 3_600_000, 18_000), win('week', 31, 4 * 86_400_000, 604_800)], file: { adapter: 'openai-compat', credential: 'sk-hidden', first_event_wait: 45 }, discovery: { models: ['glm-5.3', 'glm-5.3-air'], fetched_at: at(-3_600_000), attempted_at: at(-3_600_000), last_error: null, last_error_status: null } },
  { id: 'glm-spare', adapter: 'openai-compat', preset: 'glm-coding', models: ['glm-5.3'], max: 4, active: 0, state: 'cooling', reason: 'rate_limit', recoverMs: 13 * MIN, quota: [win('5h', 88, 3_600_000, 18_000)] },
  { id: 'minimax-a', adapter: 'openai-compat', preset: 'minimax-token', models: ['MiniMax-M3'], max: 8, active: 0, state: 'quota_exhausted', reason: 'quota', recoverMs: 2 * 3_600_000, canRestore: true, quota: [win('5h', 100, 2 * 3_600_000, 18_000)] },
  { id: 'deepseek-a', adapter: 'openai-compat', preset: 'deepseek', models: ['deepseek-v4-pro'], max: 10, active: 1, state: 'low_balance', reason: 'balance_low', needs: true, balances: [{ currency: 'CNY', total: '38.20', granted: '0', topped_up: '38.20' }] },
  { id: 'deepseek-b', adapter: 'openai-compat', preset: 'deepseek', models: ['deepseek-v4-pro'], max: 0, active: 2, balances: [{ currency: 'CNY', total: '512.00', granted: '12.00', topped_up: '500.00' }] },
  { id: 'codex-a', adapter: 'codex', preset: 'codex', models: ['gpt-5.5-codex'], max: 4, active: 0, state: 'locked', reason: 'credential_locked', needs: true, locked: true, quota: [win('5h', 12, 3_600_000, 18_000)] },
  { id: 'qwen.backup', adapter: 'openai-compat', preset: 'qwen-token-plan', models: ['qwen3-coder-plus'], max: 6, active: 0, state: 'breaker_open', reason: 'breaker', recoverMs: 6 * MIN },
  { id: 'new', adapter: 'openai-compat', preset: 'kimi-code', models: [], auto: true, max: 4, active: 0, discovery: null },
  { id: 'custom-a', adapter: 'anthropic', preset: null, models: ['claude-sonnet-5-5'], max: 4, active: 0, state: 'quota_tight', reason: 'quota_tight', quota: [win('5h', 91, 2 * 3_600_000, 18_000)], proxy: true },
  { id: 'ds-probe', adapter: 'openai-compat', preset: 'deepseek', models: ['deepseek-v4-pro'], max: 4, active: 0, state: 'half_open', reason: 'breaker', recoverMs: 2 * MIN },
  { id: 'ds-mixed', adapter: 'openai-compat', preset: 'deepseek', models: ['deepseek-v4-pro'], max: 4, active: 0, state: 'cooling', reason: 'balance_low', needs: true, recoverMs: 30 * MIN, balances: [{ currency: 'CNY', total: '9.50', granted: '0', topped_up: '9.50' }] },
  { id: 'ds-empty', adapter: 'openai-compat', preset: 'deepseek', models: [], max: 4, active: 0, state: 'balance_exhausted', reason: 'balance_exhausted', needs: true, balances: [{ currency: 'CNY', total: '0.00', granted: '0', topped_up: '0.00' }], file: null, fileStatus: 'missing' },
]

const CROWD = 50
const TEMPLATES = SPECS.filter((s) => s.models.length > 0)
const crowded = (): Spec[] => [
  ...SPECS,
  ...Array.from({ length: CROWD - SPECS.length }, (_, i): Spec => {
    const { adapter, preset, models } = TEMPLATES[i % TEMPLATES.length]
    return { id: `pool-${String(i + 1).padStart(2, '0')}`, adapter, preset, models, max: 8, active: i % 4 }
  }),
]

const failure = (code: string, status: number, message?: string) => (message === undefined ? { code, status } : { code, status, message })
const nothing = <T>(value: T): Promise<T> => Promise.resolve(value)

function row(s: Spec): AccountRow {
  const state = s.state ?? 'normal'
  const cooling = state === 'cooling' || state === 'breaker_open' || state === 'half_open' || state === 'quota_exhausted'
  const recovers = s.recoverMs === undefined ? null : at(s.recoverMs)
  const quota: Quota | null = s.quota || s.balances ? { windows: s.quota ?? [], ...(s.balances ? { balances: s.balances } : {}), observed_at: at(-60_000) } : null
  return {
    id: s.id,
    adapter: s.adapter,
    source_tags: SOURCE_TAGS[s.id] ?? [],
    models: s.models,
    configured_models: s.auto ? [] : s.models,
    auto_models: s.auto ?? false,
    exclude_models: [],
    discovery: s.discovery === undefined ? null : s.discovery,
    generation: 1,
    cooldown_until: state === 'cooling' ? recovers : null,
    credential_locked: s.locked ?? false,
    model_cooldowns: [],
    quota,
    breaker: { state: state === 'breaker_open' ? 'open' : state === 'half_open' ? 'half_open' : 'closed', open_until: state === 'breaker_open' ? recovers : null, consecutive_failures: state === 'breaker_open' ? 5 : 0, samples: 20, failures: state === 'breaker_open' ? 5 : 0, health: 0.9 },
    admission: { active: s.active ?? 0, queued: 0 },
    limits: { max_concurrency: s.max ?? 4, queue_limit: 8, queue_wait_seconds: 30, max_rpm: 0 },
    weight: 1,
    priority: 0,
    preset: s.preset,
    proxy_set: s.proxy ?? false,
    state,
    state_reason: s.reason ?? null,
    recovers_at: cooling ? recovers : null,
    callable: !s.needs && !cooling && !s.locked,
    needs_person: s.needs ?? false,
    can_restore_quota: s.canRestore ?? false,
  }
}

const zeroMetrics = (calls: number, attempts: number, failed: number): StatsMetrics => ({
  calls,
  segments: { first_try: calls, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 },
  outcomes: {},
  codes: {},
  attempts,
  failed_attempts: failed,
  blocked_failures: 0,
  blocked_by_category: {},
  switches: 0,
  switched_calls: 0,
  queued_calls: 0,
  waited_calls: 0,
  call_hours: 0,
  sessions: 0,
  usage: addUsage(Array.from({ length: calls }, (_, i) => chatUsage(i))),
  ...NO_MONEY,
  waits: {},
  waits_partial: false,
  last_call_at: calls > 0 ? at(-5 * MIN) : null,
})

const HOUR = 3_600_000
const EACH = { cost_micros: 11_100, list_cost_micros: 12_300 }
const spentOn = (calls: number, unpriced: number): Pick<StatsMetrics, keyof typeof NO_MONEY> => {
  const sum = (each: number): number | null => (calls === 0 ? null : calls * each)
  return { cost_micros: sum(EACH.cost_micros), list_cost_micros: sum(EACH.list_cost_micros), failed_cost_micros: sum(2_220), blocked_cost_micros: sum(1_110), unpriced_calls: unpriced, list_unpriced_calls: unpriced, cost_missing_calls: 0 }
}
const hourlyBuckets = (total: number, seed: number, priced: boolean): StatsBucket[] => {
  const first = firstBucketStart(NOW_MS - 24 * HOUR, HOUR)
  return Array.from({ length: 25 }, (_, i) => {
    const calls = total === 0 ? 0 : Math.max(0, Math.round((total / 24) * (1 + Math.sin((i + seed) / 2.5))))
    return { from: nineOf(first + i * HOUR), to: nineOf(first + (i + 1) * HOUR), calls, segments: { first_try: calls, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 }, cost_micros: priced && calls > 0 ? calls * EACH.cost_micros : null, list_cost_micros: priced && calls > 0 ? calls * EACH.list_cost_micros : null }
  })
}

const withoutSecrets = (o: OpenObject): OpenObject => {
  const { credential: _credential, proxy: _proxy, ...rest } = o
  return rest
}

const cleanFile = (f: AccountFileView): AccountFileView => ({ ...withoutSecrets(f), adapter: f.adapter })

const isObject = (v: unknown): v is OpenObject => typeof v === 'object' && v !== null && !Array.isArray(v)
function mergePatch(base: OpenObject, patch: OpenObject): OpenObject {
  const out: OpenObject = { ...base }
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete out[k]
    else if (isObject(v) && isObject(out[k])) out[k] = mergePatch(out[k], v)
    else out[k] = v
  }
  return out
}

const OK = (account: string, reload: Reload = { results: [], watch_errors: [] }) => ({ account, result: 'applied' as const, reload })
const ACCOUNT_ID = /^[a-zA-Z0-9_-][a-zA-Z0-9._-]*$/

type ReloginEnd = 'done' | 'account_mismatch' | 'account_changed'

interface Login {
  session: string
  account: string
  polls: number
  status: 'pending' | 'writing' | 'done' | 'failed' | 'cancelled'
  body: OpenObject
  end?: ReloginEnd
  error?: 'account_mismatch' | 'account_changed'
}

export interface WorldScript {
  relogin?: Record<string, ReloginEnd>
  me?: string
  pricing?: PricingMode
  rate?: RateMode
  budgets?: BudgetsMode
  ledger?: boolean
  live?: LiveWorld
  crowd?: boolean
}

const unpriced = (): never => {
  throw failure('pricing_unavailable', 503)
}
const noLedger = (): Promise<never> => Promise.reject(failure('ledger_unavailable', 503))
const unrecorded = (team: Pick<AdminApi, 'myProject' | 'myProjects'>): Partial<AdminApi> => ({
  calls: noLedger,
  callsStats: noLedger,
  call: noLedger,
  events: noLedger,
  event: noLedger,
  myCalls: noLedger,
  myCallsStats: noLedger,
  myCall: noLedger,
  myProjects: async () => ({ projects: (await team.myProjects()).projects.map((p) => ({ ...p, own_summary: null })) }),
  myProject: async (name) => ({ ...(await team.myProject(name)), own_summary: null }),
})

export function createWorld(script: WorldScript = {}): AdminApi {
  const book = pricingBook(script.pricing ?? 'off', script.rate ?? 'live')
  const ledger = eventRoutes(book)
  const first = script.crowd ? crowded() : SPECS
  let specs = first.map((s) => ({ ...s }))
  const initialModels = new Map(first.map((s) => [s.id, s.models]))
  const files = new Map<string, AccountFileView>()
  let login: Login | null = null
  let started = 0

  const find = (id: string) => specs.find((s) => s.id === id)
  const need = (id: string): Spec => {
    const s = find(id)
    if (!s) throw failure('account_not_found', 404)
    return s
  }
  const advance = (l: Login): void => {
    if (l.status === 'pending' && l.polls >= 2) {
      if (l.end === 'account_mismatch') Object.assign(l, { status: 'failed', error: l.end })
      else l.status = 'writing'
    } else if (l.status === 'writing') {
      if (l.end === 'account_changed') Object.assign(l, { status: 'failed', error: l.end })
      else {
        l.status = 'done'
        const s = find(l.account)
        if (s) Object.assign(s, { state: 'normal', reason: null, needs: false, locked: false })
      }
    }
  }
  const detail = (s: Spec): AccountDetailView => {
    const stored = files.get(s.id)
    const status = s.fileStatus ?? 'current'
    const file = status === 'current' || status === 'changed' ? cleanFile(stored ?? s.file ?? { adapter: s.adapter }) : null
    return { ...row(s), snapshot_at: nine(0), file, file_status: status }
  }

  const accountStats = (): Promise<CallsStatsView> => {
    const lower = script.pricing === 'unpriced' ? 2 : 0
    const money = (calls: number, unpriced: number) => (book ? spentOn(calls, unpriced) : NO_MONEY)
    const groups = specs.map((s) => ({ ...zeroMetrics(s.active ? 40 : 0, s.active ? 52 : 0, s.active ? 4 : 0), ...money(s.active ? 40 : 0, s.id === 'deepseek-a' ? lower : 0), key: s.id, buckets: hourlyBuckets(s.active ? 40 : 0, s.id.length, book !== undefined) }))
    return nothing({ snapshot_at: nine(0), ...(book?.rates ?? PRICING_OFF), window: { from: nine(-86_400_000), to: nine(0), requested_from: null, period: 'last:24h', clipped: false }, bucket_ms: 3_600_000, total: { ...zeroMetrics(120, 130, 6), ...money(120, lower), waits: {} }, groups, buckets: [] })
  }

  let tokens: AdminToken[] = [
    { id: 'tok_ci', prefix: 'gwa_ci000001', name: 'ci-runner', permissions: ['calls.read_all', 'gateway.read'], created_at: at(-20 * 86_400_000), expires_at: at(70 * 86_400_000), status: 'active' },
    { id: 'tok_old', prefix: 'gwa_old00001', name: '旧脚本', permissions: ['gateway.read'], created_at: at(-90 * 86_400_000), expires_at: null, status: 'revoked' },
  ]
  let made = 0

  const team = teamRoutes(script.me, () => specs.map(row), book)
  const budgets = script.budgets ?? 'off'
  const live = script.live ?? liveWorld()
  live.serve(() => specs.map(row))
  const api = {
    ...team,
    ...budgetRoutes(script.me, team, () => specs.map(row), book, budgets),
    status: () => {
      const rows = specs.map(row)
      return nothing({
        version: 'dev',
        process_start: nine(-86_400_000),
        snapshot_at: nine(0),
        in_flight: rows.reduce((n, a) => n + a.admission.active, 0),
        queued: 1,
        accounts: { total: rows.length, callable: rows.filter((a) => a.callable).length, needs_person: rows.filter((a) => a.needs_person).map((a) => a.id) },
        models_without_callable: [],
        running_projects: ['alpha'],
        last_reload: null,
      })
    },
    config: () => nothing(CONFIG),
    plugins: () => nothing(PLUGINS),
    capabilities: () => {
      const priced = book ? withPricing(CAPABILITIES) : CAPABILITIES
      const limited = budgets === 'off' ? priced : withBudgets(priced)
      return nothing(script.ledger === false ? withoutLedger(limited) : limited)
    },
    accounts: () => nothing({ snapshot_at: nine(0), discovery_storage: 'file' as const, accounts: specs.map(row) }),
    account: (id: string) => nothing(detail(need(id))),
    presets: () => nothing({ presets: PRESETS }),
    counters: () => nothing({ counters: [] }),
    setPriceOverride: async (body) => (book ?? unpriced()).overrides.set(body, specs.map((s) => s.id)),
    deletePriceOverride: async (body) => (book ?? unpriced()).overrides.clear(body),
    pricing: () => (book ? nothing(book.answer(specs.map(row))) : Promise.reject(failure('pricing_unavailable', 503))),
    calls: ledger.calls,
    callsStats: (query): Promise<CallsStatsView> => (query.dimension === 'account' ? accountStats() : ledger.callsStats(query)),
    call: ledger.call,
    events: ledger.events,
    event: ledger.event,
    liveStream: (o) => live.open(false, o?.signal),
    myLiveStream: (o) => live.open(true, o?.signal),

    clearCooldown: ({ account }) => {
      const s = need(account)
      const had = s.state === 'cooling'
      if (had) Object.assign(s, { state: 'normal', reason: null, recoverMs: undefined })
      return nothing({ account, cleared: { account_cooldown: had, model_cooldowns: 0 }, remaining: { credential_locked: s.locked ?? false, breaker: 'closed' as const, breaker_open_until: null } })
    },
    resetBreaker: ({ account }) => {
      const s = need(account)
      const reset = s.state === 'breaker_open'
      if (reset) s.recoverMs = 0
      return nothing({ account, reset, breaker: row(s).breaker })
    },
    restore: ({ account }) => {
      const s = need(account)
      if (!s.canRestore) return Promise.reject(failure('restore_unsupported', 400))
      Object.assign(s, { state: 'normal', reason: null, recoverMs: undefined, quota: [win('5h', 3, 5 * 3_600_000, 18_000)] })
      return nothing({ account, result: 'restored' as const, quota: row(s).quota })
    },
    refreshModels: ({ account }) => {
      const s = need(account)
      if (s.adapter === 'codex') return Promise.reject(failure('discovery_unsupported', 400))
      const discovery: Discovery = { models: [...new Set([...s.models, 'dev-model'])], fetched_at: at(0), attempted_at: at(0), last_error: null, last_error_status: null }
      s.discovery = discovery
      if (s.auto) s.models = discovery.models ?? []
      return nothing({ account, result: 'succeeded' as const, discovery })
    },
    reload: () => nothing({ results: [{ source: 'godwit.yaml', result: 'applied' as const, reason: null }], watch_errors: [] }),
    createAccount: (body) => {
      if (!ACCOUNT_ID.test(body.account)) return Promise.reject(failure('bad_request', 400))
      if (find(body.account)) return Promise.reject(failure('account_exists', 409))
      const preset = body.preset === undefined ? null : (PRESETS.find((p) => p.id === body.preset) ?? null)
      if (body.preset !== undefined && !preset) return Promise.reject(failure('unknown_preset', 400))
      const adapter = preset?.adapter ?? (typeof body.definition.adapter === 'string' ? body.definition.adapter : null)
      if (!adapter) return Promise.reject(failure('invalid_account', 400, 'adapter: required'))
      const models = Array.isArray(body.definition.models) ? body.definition.models.map((m) => (typeof m === 'string' ? m : String((m as { name?: unknown }).name))) : []
      specs = [...specs, { id: body.account, adapter, preset: body.preset ?? null, models, auto: models.length === 0, proxy: typeof body.definition.proxy === 'string' && body.definition.proxy !== '', discovery: adapter === 'codex' ? null : { models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null } }]
      files.set(body.account, { ...withoutSecrets(body.definition), adapter })
      return nothing(OK(body.account))
    },
    updateAccount: (body) => {
      const s = need(body.account)
      const next: AccountFileView = { ...(files.get(s.id) ?? s.file ?? { adapter: s.adapter }) }
      if ('proxy' in body.patch) s.proxy = typeof body.patch.proxy === 'string' && body.patch.proxy !== ''
      for (const [k, v] of Object.entries(withoutSecrets(body.patch))) {
        if (v === null) delete next[k]
        else if (k === 'settings' && isObject(v) && isObject(next.settings)) next.settings = mergePatch(next.settings, v)
        else next[k] = v
      }
      files.set(s.id, next)
      s.models = Array.isArray(next.models) ? next.models.filter((m): m is string => typeof m === 'string') : (initialModels.get(s.id) ?? s.models)
      if (typeof next.auto_models === 'boolean') s.auto = next.auto_models
      return nothing(OK(s.id))
    },
    deleteAccount: ({ account }) => {
      need(account)
      specs = specs.filter((s) => s.id !== account)
      files.delete(account)
      return nothing(OK(account))
    },
    startCodexLogin: (body) => {
      if (find(body.account)) return Promise.reject(failure('account_exists', 409))
      login = { session: `dev-login-${++started}`, account: body.account, polls: 0, status: 'pending', body: withoutSecrets({ ...body }) }
      return nothing({ session: login.session, verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: nine(15 * MIN) })
    },
    startCodexRelogin: ({ account }) => {
      const s = find(account)
      if (!s) return Promise.reject(failure('account_not_found', 404))
      if (s.adapter !== 'codex') return Promise.reject(failure('invalid_account', 400, 'adapter: not codex'))
      if (login && login.account === account && (login.status === 'pending' || login.status === 'writing')) return Promise.reject(failure('login_in_progress', 409))
      login = { session: `dev-relogin-${++started}`, account, polls: 0, status: 'pending', body: {}, end: script.relogin?.[account] ?? 'done' }
      return nothing({ session: login.session, verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: nine(15 * MIN) })
    },
    codexLoginStatus: ({ session }) => {
      if (!login || login.session !== session) return Promise.reject(failure('login_session_not_found', 404))
      login.polls++
      if (login.end !== undefined) advance(login)
      else if (login.status === 'pending' && login.polls >= 2) login.status = 'writing'
      else if (login.status === 'writing') {
        login.status = 'done'
        specs = [...specs, { id: login.account, adapter: 'codex', preset: 'codex', models: ['gpt-5.5-codex'], auto: false, quota: [win('5h', 0, 5 * 3_600_000, 18_000)] }]
      }
      return nothing({ session, account: login.account, status: login.status, ...(login.error ? { error: login.error } : {}) })
    },
    cancelCodexLogin: ({ session }) => {
      if (!login || login.session !== session) return Promise.reject(failure('login_session_not_found', 404))
      if (login.status === 'pending') login.status = 'cancelled'
      return nothing({ session, account: login.account, status: login.status, ...(login.error ? { error: login.error } : {}) })
    },
    myTokens: () => nothing({ tokens: [...tokens] }),
    createMyToken: (body) => {
      const n = ++made
      const item: AdminToken = { id: `tok_dev${n}`, prefix: `gwa_dev${String(n).padStart(5, '0')}`, name: body.name, permissions: body.permissions ?? CAPABILITIES.permissions, created_at: at(0), expires_at: body.expires_at ?? null, status: 'active' }
      tokens = [item, ...tokens]
      return nothing({ token: `${item.prefix}_example-only-not-a-real-token`, item })
    },
    revokeMyToken: ({ id }) => {
      if (!tokens.some((x) => x.id === id)) return Promise.reject(failure('not_found', 404))
      tokens = tokens.map((x) => (x.id === id ? { ...x, status: 'revoked' } : x))
      return nothing({ id, result: 'revoked' as const })
    },
  } satisfies AdminApi
  return script.ledger === false ? { ...api, ...unrecorded(team) } : api
}

export const worldNow = NOW_MS

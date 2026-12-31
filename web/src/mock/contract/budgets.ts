import type { AdminApi } from '../../data/api'
import type { AccountRow, Budget, BudgetsAnswer, CreateBudgetBody, MyOwnBudget, MySharedBudget, UpdateBudgetBody } from '../../data/contract'
import { isRegexPattern, MODEL_PATTERN_LIMIT, modelFits } from '../../data/views/budgets'
import { modelKey } from '../../data/views/accounts'
import { PRICING_OFF, type PricingBook } from './calls'
import { at, nine, NOW_MS } from './samples'
import { MEMBER_ID, type TeamRoutes } from './team'

export type BudgetsMode = 'off' | 'empty' | 'on' | 'backfilling' | 'currency_changed' | 'log_failing'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR
const SHANGHAI = 8 * HOUR
const MONDAY = 4 * DAY
const instant = (ms: number): string => new Date(ms).toISOString()
const NOW = instant(NOW_MS)

const refuse = (code: string, status: number): never => {
  throw { code, status }
}

type Stored = Omit<Budget, 'username' | 'matched_models' | 'matched_model_count' | 'uncovered_aliases' | 'target_missing' | 'cycle_start' | 'cycle_end' | 'cap_reached' | 'problem'>
type Counted = Pick<Budget, 'metric' | 'cap' | 'cycle'>

const rule = (id: string, counted: Counted, rest: Partial<Stored> = {}): Stored => ({
  id, origin: 'store', managed_by: 'admin', project: null, user_id: null, key_id: null, model_pattern: null, cycle_hours: null,
  cap_currency: counted.metric === 'list_cost' ? 'USD' : null, enforce: true, note: '', created_at: instant(NOW_MS - 45 * DAY), updated_at: instant(NOW_MS - 20 * DAY),
  counted_since: '', used: 0, reserved: 0, estimated: 0, unpriced_attempts: 0, would_reject_calls: 0, backfilling: false, ...counted, ...rest,
})
const money = (cap: number, cycle: Budget['cycle']): Counted => ({ metric: 'list_cost', cap, cycle })
const tokens = (cap: number, cycle: Budget['cycle']): Counted => ({ metric: 'tokens', cap, cycle })
const calls = (cap: number, cycle: Budget['cycle']): Counted => ({ metric: 'requests', cap, cycle })
const BY_MEMBER = { managed_by: 'member' } as const

const RULES = (): Stored[] => [
  rule('all-month', money(111_000_000, 'month'), { origin: 'config', note: '全站每月上限', created_at: null, updated_at: null, used: 66_600_000, reserved: 330_000, estimated: 1_230_000 }),
  rule('bud_alltoken', tokens(44_400_000, 'day'), { used: 12_300_000, reserved: 88_000 }),
  rule('bud_betaweek', money(33_300_000, 'week'), { project: 'beta', used: 30_300_000, reserved: 440_000, estimated: 2_220_000, unpriced_attempts: 3 }),
  rule('bud_betaglms', tokens(6_660_000, 'day'), { project: 'beta', model_pattern: 'glm-*', used: 1_110_000 }),
  rule('bud_evalnone', calls(444, 'day'), { project: 'lab/eval', model_pattern: 'gpt-9-*' }),
  rule('bud_linday00', calls(222, 'day'), { user_id: MEMBER_ID, used: 222 }),
  rule('bud_linregex', money(11_100_000, 'month'), { user_id: MEMBER_ID, model_pattern: 're:(claude|gpt)-.*', note: '只限高价模型', used: 2_220_000 }),
  rule('bud_linhides', tokens(555_000, 'week'), { user_id: MEMBER_ID, model_pattern: 'gpt-*' }),
  rule('bud_weimonth', money(22_200_000, 'month'), { user_id: 'usr_wei', used: 3_330_000 }),
  rule('bud_linwatch', tokens(3_330_000, 'week'), { user_id: MEMBER_ID, project: 'beta', enforce: false, used: 4_440_000, would_reject_calls: 17 }),
  rule('bud_keyadmin', tokens(22_200_000, 'week'), { key_id: 'key_lin_main', used: 19_980_000 }),
  rule('bud_keyops00', calls(99, 'hours'), { key_id: 'key_adm_ops', cycle_hours: 5, used: 12 }),
  rule('bud_minemain', money(5_550_000, 'day'), { ...BY_MEMBER, key_id: 'key_lin_main', note: '白天别用太多', used: 1_110_000, estimated: 330_000 }),
  rule('bud_mineci00', calls(333, 'hours'), { ...BY_MEMBER, key_id: 'key_lin_ci', model_pattern: 'glm-5.3', cycle_hours: 5, used: 111 }),
  rule('bud_mineold0', tokens(1_110_000, 'total'), { ...BY_MEMBER, key_id: 'key_lin_old', used: 990_000 }),
]

function begun(mode: BudgetsMode): Stored[] {
  if (mode === 'off' || mode === 'empty') return []
  return RULES().map((r) => ({
    ...r,
    backfilling: mode === 'backfilling' && (r.cycle === 'month' || r.cycle === 'week'),
    cap_currency: mode === 'currency_changed' && r.cap_currency !== null ? 'EUR' : r.cap_currency,
  }))
}

function span(r: Pick<Stored, 'cycle' | 'cycle_hours' | 'created_at'>): { cycle_start: string; cycle_end: string | null } {
  const local = NOW_MS + SHANGHAI
  const step = (size: number, shift: number, clock: number): { cycle_start: string; cycle_end: string } => {
    const start = Math.floor((clock - shift) / size) * size + shift - (clock - NOW_MS)
    return { cycle_start: instant(start), cycle_end: instant(start + size) }
  }
  const day = new Date(local)
  const month = (n: number): string => instant(Date.UTC(day.getUTCFullYear(), day.getUTCMonth() + n, 1) - SHANGHAI)
  if (r.cycle === 'hours') return step((r.cycle_hours ?? 1) * HOUR, 0, NOW_MS)
  if (r.cycle === 'day') return step(DAY, 0, local)
  if (r.cycle === 'week') return step(7 * DAY, MONDAY, local)
  return r.cycle === 'month' ? { cycle_start: month(0), cycle_end: month(1) } : { cycle_start: r.created_at ?? NOW, cycle_end: null }
}

const rank = (r: Stored): number => (r.origin === 'config' ? 0 : 10) + (r.key_id !== null ? 4 : r.user_id !== null ? (r.project === null ? 2 : 3) : r.project !== null ? 1 : 0)
const UPSTREAM: Record<string, string> = { 'claude-sonnet-5-5': 'glm-relay-5' }
const LIMIT = { key: 8, person: 32, admin: 500, writes: 10, models: 20 }

function badBody(b: Partial<CreateBudgetBody>): boolean {
  const whole = (v: number | null | undefined, from: number, to: number): boolean => typeof v === 'number' && Number.isInteger(v) && v >= from && v <= to
  const pattern = b.model_pattern?.trim()
  const badPattern = pattern !== undefined && (pattern === '' || pattern.length > MODEL_PATTERN_LIMIT || (isRegexPattern(pattern) && modelFits(pattern) === null))
  const badCycle = b.cycle === 'hours' ? !whole(b.cycle_hours, 1, 168) : (b.cycle_hours ?? null) !== null
  const crossed = (b.key_id ?? null) !== null && ((b.project ?? null) !== null || (b.user_id ?? null) !== null)
  return (b.cap !== undefined && !whole(b.cap, 0, Number.MAX_SAFE_INTEGER)) || badPattern || badCycle || crossed || new TextEncoder().encode(b.note ?? '').length > 200
}

export type BudgetRoutes = Pick<AdminApi, 'budgets' | 'createBudget' | 'updateBudget' | 'deleteBudget' | 'resetBudget' | 'myBudgets' | 'createMyBudget' | 'updateMyBudget' | 'deleteMyBudget' | 'resetMyBudget'>

export function budgetRoutes(me: string | undefined, team: TeamRoutes, pool: () => AccountRow[], book: PricingBook | undefined, mode: BudgetsMode): BudgetRoutes {
  let rules = begun(mode)
  let made = 0
  let writes: number[] = []

  const enabled = (): void => void (mode === 'off' && refuse('budgets_unavailable', 503))
  const people = async () => (await team.teamUsers()).users
  const self = async (): Promise<string> => (await people()).find((u) => u.id === me)?.id ?? MEMBER_ID
  const targetOf = async (r: Pick<Stored, 'project' | 'user_id' | 'key_id'>): Promise<'ok' | 'missing' | 'inactive'> => {
    const user = r.user_id === null ? null : (await people()).find((u) => u.id === r.user_id)
    if (user === undefined || user?.status === 'disabled') return 'missing'
    if (r.project !== null && !(await team.teamProjects()).projects.some((p) => p.name === r.project)) return 'missing'
    if (r.key_id === null) return 'ok'
    const key = (await team.teamKeys({ include_archived: true })).keys.find((k) => k.id === r.key_id)
    return key === undefined ? 'missing' : key.status === 'active' ? 'ok' : 'inactive'
  }
  const inService = (accounts: readonly Pick<AccountRow, 'models'>[]): string[] => [...new Map(accounts.flatMap((a) => a.models).map((m) => [modelKey(m), m])).entries()].sort(([a], [b]) => (a < b ? -1 : 1)).map(([, m]) => m)
  const matched = (r: Stored, served: readonly string[]) => {
    const hits = r.model_pattern === null ? null : served.filter(modelFits(r.model_pattern) ?? (() => false))
    return { matched_models: hits && hits.slice(0, LIMIT.models), matched_model_count: hits && hits.length }
  }
  const problemOf = (r: Stored): Budget['problem'] => (r.metric !== 'list_cost' ? null : !book ? 'pricing_unavailable' : r.cap_currency === book.rates.currency ? null : 'currency_changed')

  const view = async (r: Stored): Promise<Budget> => {
    const served = inService(pool())
    const fits = modelFits(r.model_pattern) ?? (() => false)
    const cycle = span(r)
    return {
      ...r,
      ...cycle,
      ...matched(r, served),
      username: r.user_id === null ? null : ((await people()).find((u) => u.id === r.user_id)?.username ?? null),
      uncovered_aliases: r.model_pattern === null ? null : served.filter((m) => !fits(m) && fits(UPSTREAM[m] ?? m)),
      target_missing: (await targetOf(r)) !== 'ok',
      counted_since: r.counted_since > cycle.cycle_start ? r.counted_since : cycle.cycle_start,
      cap_reached: r.used + r.reserved >= r.cap,
      problem: problemOf(r),
    }
  }
  const ordered = (): Stored[] => [...rules].sort((a, b) => rank(a) - rank(b) || (a.id < b.id ? -1 : 1))
  const settings = (): Pick<BudgetsAnswer, 'snapshot_at' | 'timezone' | 'unpriced' | 'token_weights' | keyof typeof PRICING_OFF> => ({
    snapshot_at: nine(0),
    ...(book?.rates ?? PRICING_OFF),
    timezone: 'Asia/Shanghai',
    unpriced: 'deny',
    token_weights: { input: '1', output: '4', cache_read: '0.2', cache_write: '1.5', cache_write_1h: '3' },
  })
  const unpricedModels = (list: readonly Budget[]): BudgetsAnswer['unpriced_models'] => {
    const counted = list.filter((r) => r.metric === 'list_cost' && !r.target_missing).map((r) => modelFits(r.model_pattern))
    return (book?.answer(pool()).models ?? []).flatMap(({ upstream_model: model, list_price }) => (list_price === null && counted.some((fits) => fits?.(model)) ? [{ model, upstream_models: [UPSTREAM[model] ?? model] }] : []))
  }

  const stored = (id: string): Stored => rules.find((r) => r.id === id) ?? refuse('not_found', 404)
  const own = (r: Stored): Stored => (r.origin === 'config' ? refuse('config_read_only', 409) : r)
  const change = (r: Stored, { cap = r.cap, enforce = r.enforce, note = r.note }: UpdateBudgetBody): Stored => Object.assign(r, { cap, enforce, note, updated_at: NOW })
  const reset = (r: Stored): Stored => Object.assign(r, { used: 0, estimated: 0, unpriced_attempts: 0, would_reject_calls: 0, counted_since: NOW })
  const remove = (r: Stored) => {
    rules = rules.filter((x) => x !== r)
    return { id: r.id, result: 'deleted' as const }
  }
  const add = (body: CreateBudgetBody, managed_by: Budget['managed_by']): Stored => {
    const { metric, cap, cycle, model_pattern, project = null, user_id = null, key_id = null, cycle_hours = null, enforce = true, note = '' } = body
    const r = rule(`bud_dev${String(++made).padStart(5, '0')}`, { metric, cap, cycle }, { managed_by, project, user_id, key_id, model_pattern: model_pattern?.trim() ?? null, cycle_hours, enforce, note, created_at: NOW, updated_at: NOW, backfilling: true })
    rules.push(r)
    return r
  }
  const counts = (metric: Budget['metric'], room: boolean): void => {
    if (metric === 'list_cost' && !book) refuse('pricing_unavailable', 503)
    if (!room) refuse('too_many_budgets', 409)
  }

  const mine = async () => {
    const id = await self()
    const keys = new Set((await team.myKeys({ include_archived: true })).keys.map((k) => k.id))
    const projects = new Set((await team.myProjects()).projects.map((p) => p.name))
    const served = inService((await team.mySources()).sources)
    const personal = (r: Stored): boolean => r.user_id === id || (r.key_id !== null && keys.has(r.key_id))
    const shared = (r: Stored): boolean => r.user_id === null && r.key_id === null && (r.project === null || projects.has(r.project))
    const reaches = (r: Stored): boolean => r.managed_by === 'member' || r.model_pattern === null || matched(r, served).matched_model_count !== 0
    const listed = ordered().filter((r) => (personal(r) || shared(r)) && reaches(r))
    return { keys, served, listed, own: listed.filter(personal), shared: listed.filter(shared) }
  }
  const seen = (r: Stored, served: readonly string[]) => ({ ...matched(r, served), model_pattern: r.managed_by === 'admin' && r.model_pattern !== null && isRegexPattern(r.model_pattern) ? null : r.model_pattern })
  const ownView = async (r: Stored, served: readonly string[]): Promise<MyOwnBudget> => {
    const { user_id: _user, username: _name, uncovered_aliases: _aliases, note, ...rest } = await view(r)
    return { ...rest, ...seen(r, served), editable: r.managed_by === 'member', note: r.managed_by === 'member' ? note : null }
  }
  const sharedView = async (r: Stored, served: readonly string[]): Promise<MySharedBudget> => {
    const { user_id: _user, username: _name, key_id: _key, uncovered_aliases: _aliases, note: _note, target_missing: _missing, created_at: _made, updated_at: _changed, unpriced_attempts: _unpriced, would_reject_calls: _would, backfilling: _filling, ...rest } = await view(r)
    return { ...rest, ...seen(r, served), editable: false }
  }
  const editable = async (id: string, live: boolean) => {
    enabled()
    const { listed, served } = await mine()
    const r = listed.find((x) => x.id === id) ?? refuse('not_found', 404)
    if (r.managed_by !== 'member') refuse('forbidden', 403)
    if (live && (await targetOf(r)) !== 'ok') refuse('key_not_active', 409)
    return { r, served }
  }
  const paced = (): void => {
    writes = writes.filter((t) => t > Date.now() - MINUTE)
    if (writes.length >= LIMIT.writes) refuse('rate_limited', 429)
    writes.push(Date.now())
  }

  return {
    budgets: async () => {
      enabled()
      const list = await Promise.all(ordered().map(view))
      const failing = mode === 'log_failing'
      return { ...settings(), count_log: { storage: 'file', write_errors: failing ? 12 : 0, last_error_at: failing ? at(-MINUTE) : null, failing_since: failing ? at(-10 * MINUTE) : null }, unpriced_models: unpricedModels(list), rules: list }
    },
    createBudget: async (body) => {
      if (badBody(body)) refuse('bad_request', 400)
      enabled()
      const target = await targetOf({ project: body.project ?? null, user_id: body.user_id ?? null, key_id: body.key_id ?? null })
      if (target === 'missing') refuse('not_found', 404)
      if (target === 'inactive') refuse('key_not_active', 409)
      counts(body.metric, rules.length < LIMIT.admin)
      return view(add(body, 'admin'))
    },
    updateBudget: async (body) => {
      if (badBody(body)) refuse('bad_request', 400)
      enabled()
      return view(change(own(stored(body.id)), body))
    },
    deleteBudget: async ({ id }) => (enabled(), remove(own(stored(id)))),
    resetBudget: async ({ id }) => (enabled(), view(reset(stored(id)))),

    myBudgets: async () => {
      enabled()
      const my = await mine()
      return { ...settings(), own: await Promise.all(my.own.map((r) => ownView(r, my.served))), shared: await Promise.all(my.shared.map((r) => sharedView(r, my.served))) }
    },
    createMyBudget: async (body) => {
      enabled()
      const { keys, served } = await mine()
      if (!keys.has(body.key_id)) refuse('not_found', 404)
      if ((await targetOf({ project: null, user_id: null, key_id: body.key_id })) !== 'ok') refuse('key_not_active', 409)
      if (badBody(body)) refuse('bad_request', 400)
      const theirs = rules.filter((r) => r.managed_by === 'member' && r.key_id !== null && keys.has(r.key_id))
      counts(body.metric, theirs.length < LIMIT.person && theirs.filter((r) => r.key_id === body.key_id).length < LIMIT.key)
      paced()
      return ownView(add(body, 'member'), served)
    },
    updateMyBudget: async (body) => {
      const { r, served } = await editable(body.id, true)
      if (badBody(body)) refuse('bad_request', 400)
      paced()
      return ownView(change(r, body), served)
    },
    deleteMyBudget: async ({ id }) => {
      const { r } = await editable(id, false)
      paced()
      return remove(r)
    },
    resetMyBudget: async ({ id }) => {
      const { r, served } = await editable(id, true)
      paced()
      return ownView(reset(r), served)
    },
  }
}

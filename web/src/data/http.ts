import { callsQueryString, checkedEventId, eventsQueryString, myCallsQueryString, myKeysQueryString, myStatsQueryString, statsQueryString, teamKeysQueryString, type AdminApi, type CallDetail, type EventBytes, type ReadOptions, type SessionApi } from './api'
import type { Backend } from './backend'
import {
  BUDGET_SPEC,
  expectShape,
  MY_BUDGET_SPEC,
  readAccountDetail,
  readBudgets,
  readCallsStats,
  readCapabilities,
  readEventDetail,
  readEvents,
  readMyBudgets,
  readPresets,
  readPricing,
  type AccountsAnswer,
  type BootstrapResult,
  type Budget,
  type BudgetsAnswer,
  type Capabilities,
  type ChangePasswordResult,
  type ClearCooldown,
  type CodexLoginStarted,
  type CodexLoginStatus,
  type Config,
  type Counters,
  type CreateMyTokenResult,
  type DeleteBudgetResult,
  type DeleteResult,
  type ErrorBody,
  type EventDetail,
  type EventsAnswer,
  type MyTokensAnswer,
  type Plugins,
  type PriceOverrideResult,
  type Pricing,
  type RefreshModels,
  type Reload,
  type ResetBreaker,
  type Restore,
  type RevokeMyTokenResult,
  type SignInResult,
  type SignOutResult,
  type Spec,
  type Status,
  type WriteResult,
  type CallsAnswer,
  type AccountDetail,
  type DeleteGroupResult,
  type DeleteProjectResult,
  type DisableKeyResult,
  type IssuedKey,
  type IssuedMyKey,
  type MyBudgetsAnswer,
  type MyCallDetail,
  type MyCallsAnswer,
  type MyCallsStatsAnswer,
  type MyKeyDetail,
  type MyKeysAnswer,
  type MyOwnBudget,
  type MyProject,
  type MyProjectsAnswer,
  type MySourcesAnswer,
  type ProjectMemberBody,
  type ProjectMemberResult,
  type TeamGroup,
  type TeamGroupsAnswer,
  type TeamKey,
  type TeamKeysAnswer,
  type TeamProject,
  type TeamProjectsAnswer,
  type TeamUser,
  type TeamUsersAnswer,
  badAnswer,
} from './contract'
import type { Failure } from './errors'
import { settleProbe, settleRead, settleWrite, stamp } from './poll'
import { SESSION_RECHECK_MS, sessionSnapshot, superseded, trackNormal } from './session'
import type { components } from '../api/generated/openapi'

export const routeTable = {
  accounts: { method: 'GET', path: '/admin/v1/accounts' },
  counters: { method: 'GET', path: '/admin/v1/counters' },
  presets: { method: 'GET', path: '/admin/v1/presets' },
  pricing: { method: 'GET', path: '/admin/v1/pricing' },
  set_price_override: { method: 'POST', path: '/admin/v1/pricing/overrides/set', browserOnly: true },
  delete_price_override: { method: 'POST', path: '/admin/v1/pricing/overrides/delete', browserOnly: true },
  clear_cooldown: { method: 'POST', path: '/admin/v1/accounts/clear-cooldown' },
  reset_breaker: { method: 'POST', path: '/admin/v1/accounts/reset-breaker' },
  restore: { method: 'POST', path: '/admin/v1/accounts/restore' },
  refresh_models: { method: 'POST', path: '/admin/v1/accounts/refresh-models' },
  reload: { method: 'POST', path: '/admin/v1/reload' },
  create_account: { method: 'POST', path: '/admin/v1/accounts/create' },
  update_account: { method: 'POST', path: '/admin/v1/accounts/update' },
  delete_account: { method: 'POST', path: '/admin/v1/accounts/delete' },
  codex_login_start: { method: 'POST', path: '/admin/v1/codex/login/start' },
  codex_login_relogin: { method: 'POST', path: '/admin/v1/codex/login/relogin' },
  codex_login_status: { method: 'POST', path: '/admin/v1/codex/login/status' },
  codex_login_cancel: { method: 'POST', path: '/admin/v1/codex/login/cancel' },
  bootstrap: { method: 'POST', path: '/admin/v1/bootstrap', browserOnly: true },
  sign_in: { method: 'POST', path: '/admin/v1/sign-in', browserOnly: true },
  sign_out: { method: 'POST', path: '/admin/v1/sign-out', browserOnly: true },
  change_my_password: { method: 'POST', path: '/admin/v1/my/password', browserOnly: true },
  my_tokens: { method: 'GET', path: '/admin/v1/my/tokens' },
  create_my_token: { method: 'POST', path: '/admin/v1/my/tokens', browserOnly: true },
  revoke_my_token: { method: 'POST', path: '/admin/v1/my/tokens/revoke' },
  status: { method: 'GET', path: '/admin/v1/status' },
  config: { method: 'GET', path: '/admin/v1/config' },
  plugins: { method: 'GET', path: '/admin/v1/plugins' },
  capabilities: { method: 'GET', path: '/admin/v1/capabilities' },
  account: { method: 'GET', path: '/admin/v1/accounts/{id}' },
  calls: { method: 'GET', path: '/admin/v1/calls' },
  calls_stats: { method: 'GET', path: '/admin/v1/calls/stats' },
  call_detail: { method: 'GET', path: '/admin/v1/calls/{id}' },
  live_stream: { method: 'GET', path: '/admin/v1/live/stream', browserOnly: true },
  my_live_stream: { method: 'GET', path: '/admin/v1/my/live/stream', browserOnly: true },
  events: { method: 'GET', path: '/admin/v1/events' },
  event_detail: { method: 'GET', path: '/admin/v1/events/{id}' },
  my_sources: { method: 'GET', path: '/admin/v1/my/sources' },
  my_projects: { method: 'GET', path: '/admin/v1/my/projects' },
  my_project: { method: 'GET', path: '/admin/v1/my/projects/{name}' },
  my_calls: { method: 'GET', path: '/admin/v1/my/calls' },
  my_calls_stats: { method: 'GET', path: '/admin/v1/my/calls/stats' },
  my_call: { method: 'GET', path: '/admin/v1/my/calls/{id}' },
  my_keys: { method: 'GET', path: '/admin/v1/my/keys' },
  create_my_key: { method: 'POST', path: '/admin/v1/my/keys', browserOnly: true },
  my_key: { method: 'GET', path: '/admin/v1/my/keys/{id}' },
  derive_my_key: { method: 'POST', path: '/admin/v1/my/keys/derive', browserOnly: true },
  rotate_my_key: { method: 'POST', path: '/admin/v1/my/keys/rotate', browserOnly: true },
  narrow_my_key: { method: 'POST', path: '/admin/v1/my/keys/narrow', browserOnly: true },
  disable_my_key: { method: 'POST', path: '/admin/v1/my/keys/disable' },
  team_users: { method: 'GET', path: '/admin/v1/users' },
  create_user: { method: 'POST', path: '/admin/v1/users', browserOnly: true },
  team_user: { method: 'GET', path: '/admin/v1/users/{id}' },
  change_user_role: { method: 'POST', path: '/admin/v1/users/role', browserOnly: true },
  reset_user_password: { method: 'POST', path: '/admin/v1/users/reset-password', browserOnly: true },
  enable_user: { method: 'POST', path: '/admin/v1/users/enable', browserOnly: true },
  disable_user: { method: 'POST', path: '/admin/v1/users/disable' },
  change_user_access: { method: 'POST', path: '/admin/v1/users/access' },
  team_groups: { method: 'GET', path: '/admin/v1/groups' },
  team_group: { method: 'GET', path: '/admin/v1/groups/{name}' },
  create_group: { method: 'POST', path: '/admin/v1/groups/create' },
  update_group: { method: 'POST', path: '/admin/v1/groups/update' },
  delete_group: { method: 'POST', path: '/admin/v1/groups/delete' },
  team_projects: { method: 'GET', path: '/admin/v1/projects' },
  team_project: { method: 'GET', path: '/admin/v1/projects/{name}' },
  create_project: { method: 'POST', path: '/admin/v1/projects/create' },
  update_project: { method: 'POST', path: '/admin/v1/projects/update' },
  delete_project: { method: 'POST', path: '/admin/v1/projects/delete' },
  grant_project_member: { method: 'POST', path: '/admin/v1/projects/members/grant' },
  revoke_project_member: { method: 'POST', path: '/admin/v1/projects/members/revoke' },
  team_keys: { method: 'GET', path: '/admin/v1/keys' },
  create_key: { method: 'POST', path: '/admin/v1/keys', browserOnly: true },
  team_key: { method: 'GET', path: '/admin/v1/keys/{id}' },
  derive_key: { method: 'POST', path: '/admin/v1/keys/derive', browserOnly: true },
  rotate_key: { method: 'POST', path: '/admin/v1/keys/rotate', browserOnly: true },
  change_key_access: { method: 'POST', path: '/admin/v1/keys/access', browserOnly: true },
  disable_key: { method: 'POST', path: '/admin/v1/keys/disable' },
  budgets: { method: 'GET', path: '/admin/v1/budgets' },
  create_budget: { method: 'POST', path: '/admin/v1/budgets/create', browserOnly: true },
  update_budget: { method: 'POST', path: '/admin/v1/budgets/update', browserOnly: true },
  delete_budget: { method: 'POST', path: '/admin/v1/budgets/delete', browserOnly: true },
  reset_budget: { method: 'POST', path: '/admin/v1/budgets/reset', browserOnly: true },
  my_budgets: { method: 'GET', path: '/admin/v1/my/budgets' },
  create_my_budget: { method: 'POST', path: '/admin/v1/my/budgets/create', browserOnly: true },
  update_my_budget: { method: 'POST', path: '/admin/v1/my/budgets/update', browserOnly: true },
  delete_my_budget: { method: 'POST', path: '/admin/v1/my/budgets/delete', browserOnly: true },
  reset_my_budget: { method: 'POST', path: '/admin/v1/my/budgets/reset', browserOnly: true },
} as const
type RouteId = keyof typeof routeTable
const path = (id: RouteId): string => routeTable[id].path
const withId = (id: RouteId, value: string): string => path(id).replace(/\{(?:id|name)\}/, () => encodeURIComponent(value))

const HEADERS = { accept: 'application/json', 'content-type': 'application/json' }
const EVENTS_TYPE = 'text/event-stream'

async function failure(r: Response, signal?: AbortSignal): Promise<Failure> {
  const body: Partial<ErrorBody> | null = await r.json().catch(() => null)
  if (signal?.aborted) throw superseded()
  const code = body?.error?.code ?? `http_${r.status}`
  const message = code === 'invalid_account' && typeof body?.error?.message === 'string' && body.error.message.length <= 200 ? body.error.message : undefined
  const wait = retryAfter(r)
  return { code, status: r.status, ...(message === undefined ? {} : { message }), ...(wait === null ? {} : { retry_after_s: wait }) }
}

function retryAfter(r: Response): number | null {
  const raw = r.headers.get('retry-after')?.trim() ?? ''
  return /^[0-9]{1,9}$/.test(raw) ? Number(raw) : null
}

async function answerTo(request: () => Promise<Response>, signal?: AbortSignal): Promise<Response> {
  let r: Response
  try {
    r = await request()
  } catch {
    if (signal?.aborted) throw superseded()
    throw { code: 'network_error', status: 0 }
  }
  if (!r.ok) throw await failure(r, signal)
  return r
}
const send = (url: string, init: RequestInit): Promise<Response> => answerTo(() => fetch(url, { ...init, credentials: 'same-origin' }), init.signal ?? undefined)

const jsonOf = async (r: Response, signal?: AbortSignal): Promise<unknown> => {
  let body: unknown
  try {
    body = await r.json()
  } catch {
    throw signal?.aborted ? superseded() : badAnswer(r.status)
  }
  if (signal?.aborted) throw superseded()
  return body
}

const readGet = async (url: string, signal?: AbortSignal): Promise<unknown> => {
  const init: RequestInit = { headers: { accept: HEADERS.accept } }
  if (signal) init.signal = signal
  return jsonOf(await send(url, init), signal)
}
const readPost = async (url: string, body?: unknown, signal?: AbortSignal): Promise<unknown> => {
  const init: RequestInit = { method: 'POST', headers: HEADERS, body: body === undefined ? undefined : JSON.stringify(body) }
  if (signal) init.signal = signal
  return jsonOf(await send(url, init), signal)
}

type Check<T> = (answer: T) => void
const checked = <T>(answer: T, check?: Check<T>): T => {
  check?.(answer)
  return answer
}
const get = <T>(url: string, spec: Spec, opts?: ReadOptions, check?: Check<T>): Promise<T> => {
  const s = stamp()
  return settleRead(s, trackNormal(async () => checked(expectShape<T>(await readGet(url, opts?.signal), spec), check)))
}
const post = <T>(url: string, spec: Spec, body?: unknown, check?: Check<T>): Promise<T> => {
  const s = stamp()
  return settleWrite(s, trackNormal(async () => checked(expectShape<T>(await readPost(url, body), spec), check)))
}

const postRead = <T>(url: string, spec: Spec, body: unknown, opts?: ReadOptions, check?: Check<T>): Promise<T> => {
  const s = stamp()
  return settleRead(s, trackNormal(async () => checked(expectShape<T>(await readPost(url, body, opts?.signal), spec), check)))
}

const openStream = (url: string, opts?: ReadOptions): Promise<EventBytes> => {
  const s = stamp()
  return settleRead(
    s,
    trackNormal(async () => {
      const r = await send(url, { headers: { accept: EVENTS_TYPE }, ...(opts?.signal ? { signal: opts.signal } : {}) })
      if (r.body && r.headers.get('content-type')?.startsWith(EVENTS_TYPE)) return r.body
      await r.body?.cancel()
      throw badAnswer(r.status)
    }),
  )
}

const appliedFor =
  (account: string): Check<WriteResult> =>
  (a) => {
    if (a.result !== 'applied' || a.account !== account) throw badAnswer()
  }
const actedOn =
  (account: string): Check<ResetBreaker> =>
  (a) => {
    if (a.account !== account) throw badAnswer()
  }
const detailOf =
  (id: string): Check<AccountDetail> =>
  (a) => {
    if (a.id !== id) throw badAnswer()
  }
const eventOf =
  (id: string): Check<EventDetail> =>
  (a) => {
    if (a.event.id !== id) throw badAnswer()
  }
const tokenNamed =
  (name: string): Check<CreateMyTokenResult> =>
  (a) => {
    if (!a.token.startsWith('gwa_') || a.item.name !== name) throw badAnswer()
  }
const revokedFor =
  (id: string): Check<RevokeMyTokenResult> =>
  (a) => {
    if (a.result !== 'revoked' || a.id !== id) throw badAnswer()
  }
const identified =
  <T extends { id: string }>(id: string): Check<T> =>
  (a) => {
    if (a.id !== id) throw badAnswer()
  }
const named =
  <T extends { name: string }>(name: string): Check<T> =>
  (a) => {
    if (a.name !== name) throw badAnswer()
  }
const ended =
  <T extends { result: string }>(result: T['result'], of: Check<T>): Check<T> =>
  (a) => {
    of(a)
    if (a.result !== result) throw badAnswer()
  }
const membership =
  (body: ProjectMemberBody, result: ProjectMemberResult['result']): Check<ProjectMemberResult> =>
  (a) => {
    if (a.user_id !== body.user_id || a.project !== body.project || a.result !== result) throw badAnswer()
  }
const madeOn =
  (key: string): Check<MyOwnBudget> =>
  (a) => {
    if (a.key_id !== key) throw badAnswer()
  }
const issued =
  <T extends { key: string; item: object }>(of: Check<T['item']>): Check<T> =>
  (a) => {
    if (!a.key.startsWith('gwk_')) throw badAnswer()
    of(a.item)
  }
const sessionFor =
  (session: string): Check<CodexLoginStatus> =>
  (a) => {
    if (a.session !== session) throw badAnswer()
  }

const REPORT: Spec = { results: 'array', watch_errors: 'array' }
const WRITE: Spec = { account: 'string', result: 'string', reload: REPORT }
const DISCOVERY: Spec = { models: 'nullable-array', fetched_at: 'nullable-string', attempted_at: 'nullable-string', last_error: 'nullable-string', last_error_status: 'nullable-number' }
const LOGIN_STARTED: Spec = { session: 'string', verification_url: 'string', user_code: 'string', expires_at: 'string' }
const LOGIN_SESSION: Spec = { session: 'string', account: 'string', status: 'string' }

const STATUS: Spec = {
  version: 'string',
  process_start: 'string',
  snapshot_at: 'string',
  in_flight: 'number',
  queued: 'number',
  accounts: { total: 'number', callable: 'number', needs_person: 'array' },
  models_without_callable: 'array',
  running_projects: 'array',
  last_reload: 'nullable-object',
}
const CONFIG: Spec = {
  config_path: 'string',
  accounts_dir: 'string',
  listen: 'string',
  models: 'array',
  policies: 'array',
  keys: 'array',
  auth_plugins: 'array',
  keys_listed: 'boolean',
  keys_complete: 'boolean',
  byok: 'boolean',
  proxy_set: 'boolean',
  forward_all_headers: 'boolean',
  expose_account_headers: 'boolean',
  records: 'object',
}

const PRESETS: Spec = { presets: 'array' }
const RATES: Spec = {
  currency: 'nullable-string',
  display_currency: 'nullable-string',
  display_rate: 'nullable-string',
  display_rate_source: 'nullable-string',
  display_rate_at: 'nullable-string',
  display_rate_stale: 'nullable-boolean',
}
const PRICING: Spec = {
  ...RATES,
  snapshot_at: 'string',
  currency: 'string',
  price_version: 'string',
  catalog_version: 'string',
  catalog_source: 'string',
  catalog_fetched_at: 'string',
  catalog_stale: 'boolean',
  catalog_last_error_at: 'nullable-string',
  fx_last_error_at: 'nullable-string',
  conversion_rates: 'array',
  cost_log: { storage: 'string', write_errors: 'number', dropped: 'number', last_error_at: 'nullable-string' },
  models: 'array',
  unmatched_accounts: 'array',
  overrides: 'nullable-array',
  account_rates: 'array',
}
const PRICE_WRITE: Spec = { revision: 'nullable-number', price_version: 'string' }
const BREAKER: Spec = { state: 'string', open_until: 'nullable-string', consecutive_failures: 'number', samples: 'number', failures: 'number', health: 'nullable-number' }
const TOKEN: Spec = { id: 'string', prefix: 'string', name: 'string', permissions: 'array', created_at: 'string', expires_at: 'nullable-string', status: 'string' }

const USER: Spec = { id: 'string', username: 'string', role: 'string', status: 'string', groups: 'array', projects: 'array' }
const GROUP: Spec = { name: 'string', description: 'string', source_access: 'object', model_access: 'object', members: 'array' }
const PROJECT: Spec = { name: 'string', origin: 'string', members: 'array', models: 'nullable-array', accounts: 'nullable-array' }
const MY_PROJECT: Spec = { name: 'string', is_personal: 'boolean', origin: 'string', models: 'nullable-array', own_summary: 'nullable-object' }
const KEY: Spec = { id: 'string', name: 'string', owner_id: 'string', parent_id: 'nullable-string', bound_project: 'nullable-string', projects: 'array', model_access: 'nullable-object', source_access: 'nullable-object', allowed_cidrs: 'array', status: 'string' }
const BUDGET_SETTINGS: Spec = { ...RATES, snapshot_at: 'string', timezone: 'string', unpriced: 'string', token_weights: { input: 'string', output: 'string', cache_read: 'string', cache_write: 'string', cache_write_1h: 'string' } }
const BUDGETS: Spec = { ...BUDGET_SETTINGS, count_log: { storage: 'string', write_errors: 'number', last_error_at: 'nullable-string', failing_since: 'nullable-string' }, unpriced_models: 'array', rules: 'array' }
const MY_BUDGETS: Spec = { ...BUDGET_SETTINGS, own: 'array', shared: 'array' }
const ENDED_ID: Spec = { id: 'string', result: 'string' }
const ENDED_NAME: Spec = { name: 'string', result: 'string' }
const MEMBER: Spec = { user_id: 'string', project: 'string', result: 'string' }

const query = (base: string, qs: string): string => (qs ? `${base}?${qs}` : base)

export const routes: AdminApi = {
  status: (o) => get<Status>(path('status'), STATUS, o),
  config: (o) => get<Config>(path('config'), CONFIG, o),
  plugins: (o) => get<Plugins>(path('plugins'), { slots: 'array' }, o),
  capabilities: async (o) => readCapabilities(await get<unknown>(path('capabilities'), {}, o)),
  accounts: (o) => get<AccountsAnswer>(path('accounts'), { snapshot_at: 'string', discovery_storage: 'string', accounts: 'array' }, o),
  account: async (id, o) => readAccountDetail(await get<AccountDetail>(withId('account', id), { id: 'string', state: 'string', file_status: 'string', snapshot_at: 'string' }, o, detailOf(id))),
  presets: async (o) => readPresets(await get<components['schemas']['Presets']>(path('presets'), PRESETS, o)),
  counters: (o) => get<Counters>(path('counters'), { counters: 'array' }, o),
  pricing: async (o) => readPricing(await get<Pricing>(path('pricing'), PRICING, o)),
  setPriceOverride: (body) => post<PriceOverrideResult>(path('set_price_override'), PRICE_WRITE, body),
  deletePriceOverride: (body) => post<PriceOverrideResult>(path('delete_price_override'), PRICE_WRITE, body),
  calls: (q, o) => get<CallsAnswer>(query(path('calls'), callsQueryString(q)), { snapshot_at: 'string', window: 'object', total: 'number', offset: 'number', limit: 'number', rows: 'array' }, o),
  callsStats: async (q, o) =>
    readCallsStats(await get<components['schemas']['CallsStatsAnswer']>(query(path('calls_stats'), statsQueryString(q)), { snapshot_at: 'string', window: 'object', bucket_ms: 'number', total: 'object', buckets: 'array' }, o)),
  call: (id, o) => get<CallDetail>(withId('call_detail', id), { id: 'string', snapshot_at: 'string', process_start: 'string' }, o),
  events: async (q, o) =>
    readEvents(
      await get<EventsAnswer>(query(path('events'), eventsQueryString(q)), { snapshot_at: 'string', window: 'object', partial: 'boolean', events_config: 'object', total: 'number', offset: 'number', limit: 'number', events: 'array' }, o),
    ),
  event: async (id, o) =>
    readEventDetail(await get<EventDetail>(withId('event_detail', checkedEventId(id)), { snapshot_at: 'string', window: 'object', partial: 'boolean', events_config: 'object', event: 'object', impacts: 'array', totals: 'object' }, o, eventOf(id))),
  liveStream: (o) => openStream(path('live_stream'), o),
  clearCooldown: (body) => post<ClearCooldown>(path('clear_cooldown'), { account: 'string', cleared: { account_cooldown: 'boolean', model_cooldowns: 'number' }, remaining: 'object' }, body),
  resetBreaker: (body) => post<ResetBreaker>(path('reset_breaker'), { account: 'string', reset: 'boolean', breaker: BREAKER }, body, actedOn(body.account)),
  restore: (body) => post<Restore>(path('restore'), { account: 'string', result: 'string' }, body),
  refreshModels: (body) => post<RefreshModels>(path('refresh_models'), { account: 'string', result: 'string', discovery: DISCOVERY }, body),
  reload: () => post<Reload>(path('reload'), REPORT),
  createAccount: (body) => post<WriteResult>(path('create_account'), WRITE, body, appliedFor(body.account)),
  updateAccount: (body) => post<WriteResult>(path('update_account'), WRITE, body, appliedFor(body.account)),
  deleteAccount: (body) => post<DeleteResult>(path('delete_account'), WRITE, body, appliedFor(body.account)),
  startCodexLogin: (body) => post<CodexLoginStarted>(path('codex_login_start'), LOGIN_STARTED, body),
  startCodexRelogin: (body) => post<CodexLoginStarted>(path('codex_login_relogin'), LOGIN_STARTED, body),
  codexLoginStatus: (body, o) => postRead<CodexLoginStatus>(path('codex_login_status'), LOGIN_SESSION, body, o, sessionFor(body.session)),
  cancelCodexLogin: (body) => post<CodexLoginStatus>(path('codex_login_cancel'), LOGIN_SESSION, body, sessionFor(body.session)),
  myTokens: (o) => get<MyTokensAnswer>(path('my_tokens'), { tokens: 'array' }, o),
  createMyToken: (body) => post<CreateMyTokenResult>(path('create_my_token'), { token: 'string', item: TOKEN }, body, tokenNamed(body.name)),
  revokeMyToken: (body) => post<RevokeMyTokenResult>(path('revoke_my_token'), { id: 'string', result: 'string' }, body, revokedFor(body.id)),

  teamUsers: (o) => get<TeamUsersAnswer>(path('team_users'), { users: 'array' }, o),
  teamUser: (id, o) => get<TeamUser>(withId('team_user', id), USER, o, identified(id)),
  createUser: (body) => post<TeamUser>(path('create_user'), USER, body),
  changeUserRole: (body) => post<TeamUser>(path('change_user_role'), USER, body, identified(body.id)),
  resetUserPassword: (body) => post<TeamUser>(path('reset_user_password'), USER, body, identified(body.id)),
  enableUser: (body) => post<TeamUser>(path('enable_user'), USER, body, identified(body.id)),
  disableUser: (body) => post<TeamUser>(path('disable_user'), USER, body, identified(body.id)),
  changeUserAccess: (body) => post<TeamUser>(path('change_user_access'), USER, body, identified(body.id)),
  teamGroups: (o) => get<TeamGroupsAnswer>(path('team_groups'), { groups: 'array' }, o),
  teamGroup: (name, o) => get<TeamGroup>(withId('team_group', name), GROUP, o, named(name)),
  createGroup: (body) => post<TeamGroup>(path('create_group'), GROUP, body, named(body.name)),
  updateGroup: (body) => post<TeamGroup>(path('update_group'), GROUP, body, named(body.new_name ?? body.name)),
  deleteGroup: (body) => post<DeleteGroupResult>(path('delete_group'), ENDED_NAME, body, ended('deleted', named(body.name))),
  teamProjects: (o) => get<TeamProjectsAnswer>(path('team_projects'), { projects: 'array' }, o),
  teamProject: (name, o) => get<TeamProject>(withId('team_project', name), PROJECT, o, named(name)),
  createProject: (body) => post<TeamProject>(path('create_project'), PROJECT, body, named(body.name)),
  updateProject: (body) => post<TeamProject>(path('update_project'), PROJECT, body, named(body.name)),
  deleteProject: (body) => post<DeleteProjectResult>(path('delete_project'), ENDED_NAME, body, ended('deleted', named(body.name))),
  grantProjectMember: (body) => post<ProjectMemberResult>(path('grant_project_member'), MEMBER, body, membership(body, 'granted')),
  revokeProjectMember: (body) => post<ProjectMemberResult>(path('revoke_project_member'), MEMBER, body, membership(body, 'revoked')),
  teamKeys: (q, o) => get<TeamKeysAnswer>(query(path('team_keys'), teamKeysQueryString(q)), { keys: 'array' }, o),
  teamKey: (id, o) => get<TeamKey>(withId('team_key', id), KEY, o, identified(id)),
  createKey: (body) => post<IssuedKey>(path('create_key'), { key: 'string', item: KEY }, body, issued(named(body.name))),
  deriveKey: (body) => post<IssuedKey>(path('derive_key'), { key: 'string', item: KEY }, body, issued(named(body.name))),
  rotateKey: (body) => post<IssuedKey>(path('rotate_key'), { key: 'string', item: KEY }, body, issued(identified(body.id))),
  changeKeyAccess: (body) => post<TeamKey>(path('change_key_access'), KEY, body, identified(body.id)),
  disableKey: (body) => post<DisableKeyResult>(path('disable_key'), ENDED_ID, body, ended('disabled', identified(body.id))),
  budgets: async (o) => readBudgets(await get<BudgetsAnswer>(path('budgets'), BUDGETS, o)),
  createBudget: (body) => post<Budget>(path('create_budget'), BUDGET_SPEC, body),
  updateBudget: (body) => post<Budget>(path('update_budget'), BUDGET_SPEC, body, identified(body.id)),
  deleteBudget: (body) => post<DeleteBudgetResult>(path('delete_budget'), ENDED_ID, body, ended('deleted', identified(body.id))),
  resetBudget: (body) => post<Budget>(path('reset_budget'), BUDGET_SPEC, body, identified(body.id)),

  myLiveStream: (o) => openStream(path('my_live_stream'), o),
  mySources: (o) => get<MySourcesAnswer>(path('my_sources'), { snapshot_at: 'string', summary: { total: 'number', scoped_callable: 'number' }, sources: 'array' }, o),
  myProjects: (o) => get<MyProjectsAnswer>(path('my_projects'), { projects: 'array' }, o),
  myProject: (name, o) => get<MyProject>(withId('my_project', name), MY_PROJECT, o, named(name)),
  myCalls: (q, o) => get<MyCallsAnswer>(query(path('my_calls'), myCallsQueryString(q)), { snapshot_at: 'string', window: 'object', total: 'number', offset: 'number', limit: 'number', rows: 'array' }, o),
  myCallsStats: (q, o) => get<MyCallsStatsAnswer>(query(path('my_calls_stats'), myStatsQueryString(q)), { snapshot_at: 'string', window: 'object', bucket_ms: 'number', total: { waits: 'object' }, buckets: 'array' }, o),
  myCall: (id, o) => get<MyCallDetail>(withId('my_call', id), { id: 'string', snapshot_at: 'string', process_start: 'string' }, o),
  myKeys: (q, o) => get<MyKeysAnswer>(query(path('my_keys'), myKeysQueryString(q)), { keys: 'array' }, o),
  myKey: (id, o) => get<MyKeyDetail>(withId('my_key', id), KEY, o, identified(id)),
  createMyKey: (body) => post<IssuedMyKey>(path('create_my_key'), { key: 'string', item: KEY }, body, issued(named(body.name))),
  deriveMyKey: (body) => post<IssuedMyKey>(path('derive_my_key'), { key: 'string', item: KEY }, body, issued(named(body.name))),
  rotateMyKey: (body) => post<IssuedMyKey>(path('rotate_my_key'), { key: 'string', item: KEY }, body, issued(identified(body.id))),
  narrowMyKey: (body) => post<MyKeyDetail>(path('narrow_my_key'), KEY, body, identified(body.id)),
  disableMyKey: (body) => post<DisableKeyResult>(path('disable_my_key'), ENDED_ID, body, ended('disabled', identified(body.id))),
  myBudgets: async (o) => readMyBudgets(await get<MyBudgetsAnswer>(path('my_budgets'), MY_BUDGETS, o)),
  createMyBudget: (body) => post<MyOwnBudget>(path('create_my_budget'), MY_BUDGET_SPEC, body, madeOn(body.key_id)),
  updateMyBudget: (body) => post<MyOwnBudget>(path('update_my_budget'), MY_BUDGET_SPEC, body, identified(body.id)),
  deleteMyBudget: (body) => post<DeleteBudgetResult>(path('delete_my_budget'), ENDED_ID, body, ended('deleted', identified(body.id))),
  resetMyBudget: (body) => post<MyOwnBudget>(path('reset_my_budget'), MY_BUDGET_SPEC, body, identified(body.id)),
}

const browser: Pick<SessionApi, 'bootstrap' | 'signIn' | 'changeMyPassword' | 'signOut'> = {
  bootstrap: async (body) => {
    const r = await send(path('bootstrap'), { method: 'POST', headers: HEADERS, body: JSON.stringify(body) })
    const answer = expectShape<BootstrapResult>(await jsonOf(r), { result: 'string', actor: 'object' })
    if (r.status !== 200 || answer.result !== 'initialized') throw badAnswer(r.status)
  },
  changeMyPassword: async (body) => {
    const r = await send(path('change_my_password'), { method: 'POST', headers: HEADERS, body: JSON.stringify(body) })
    const answer = expectShape<ChangePasswordResult>(await jsonOf(r), { result: 'string' })
    if (r.status !== 200 || answer.result !== 'password_changed') throw badAnswer(r.status)
  },
  signIn: async (body) => {
    const r = await send(path('sign_in'), { method: 'POST', headers: HEADERS, body: JSON.stringify(body) })
    const answer = expectShape<SignInResult>(await jsonOf(r), { result: 'string', expires_at: 'string', must_change_password: 'boolean' })
    if (r.status !== 200 || answer.result !== 'signed_in' || Number.isNaN(Date.parse(answer.expires_at))) throw badAnswer(r.status)
  },
  signOut: async () => {
    const r = await send(path('sign_out'), { method: 'POST', headers: HEADERS })
    const answer = await r.json().catch(() => null)
    if (r.status !== 200 || (answer as Partial<SignOutResult> | null)?.result !== 'signed_out') throw badAnswer(r.status)
  },
}

export interface PageCheck {
  at: number
  answer: Promise<Response>
}
let pageCheck: PageCheck | null = null
export const adoptPageCheck = (check: PageCheck | undefined): void => {
  pageCheck = check ?? null
}
function takePageCheck(): Promise<Response> | null {
  const check = pageCheck
  pageCheck = null
  return check && sessionSnapshot().phase === 'unknown' && Date.now() - check.at <= SESSION_RECHECK_MS ? check.answer : null
}

async function probe(sent: Promise<Response> | null): Promise<Capabilities> {
  const s = stamp()
  const body = await settleProbe(s, sent ? answerTo(() => sent).then((r) => jsonOf(r)) : readGet(path('capabilities')))
  return readCapabilities(body)
}

const session: SessionApi = { ...browser, probeSession: () => probe(takePageCheck()), confirmSession: () => probe(null) }

export const backend: Backend = { ...routes, ...session }

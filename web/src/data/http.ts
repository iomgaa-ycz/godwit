// The production backend: the management API over HTTP. Every contract route
// the console calls is one method of `routes`, typed from the contract, and
// every request and answer goes out and comes back through here: this is the
// only file that sends requests to /admin/v1. Ordinary requests go through
// the session's tracker, so a 401 ends the session once; the poll module
// decides what a ban or a stale answer does.

import { callsQueryString, checkedEventId, eventsQueryString, myCallsQueryString, myKeysQueryString, myStatsQueryString, statsQueryString, teamKeysQueryString, type AdminApi, type CallDetail, type ReadOptions, type SessionApi } from './api'
import type { Backend } from './backend'
import {
  expectShape,
  readAccountDetail,
  readCallsStats,
  readCapabilities,
  readEventDetail,
  readEvents,
  readPresets,
  type AccountsAnswer,
  type BootstrapResult,
  type Capabilities,
  type ChangePasswordResult,
  type ClearCooldown,
  type CodexLoginStarted,
  type CodexLoginStatus,
  type Config,
  type Counters,
  type CreateMyTokenResult,
  type DeleteResult,
  type ErrorBody,
  type EventDetail,
  type EventsAnswer,
  type MyTokensAnswer,
  type Plugins,
  type RefreshModels,
  type Reload,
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
  type MyCallDetail,
  type MyCallsAnswer,
  type MyCallsStatsAnswer,
  type MyKeyDetail,
  type MyKeysAnswer,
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

/** The contract's routes by operationId: the one place a method and path are written. The contract test reads this table. */
export const routeTable = {
  accounts: { method: 'GET', path: '/admin/v1/accounts' },
  counters: { method: 'GET', path: '/admin/v1/counters' },
  presets: { method: 'GET', path: '/admin/v1/presets' },
  clear_cooldown: { method: 'POST', path: '/admin/v1/accounts/clear-cooldown' },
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
} as const
type RouteId = keyof typeof routeTable
const path = (id: RouteId): string => routeTable[id].path
/** A templated path with its one identifier encoded once, as one segment: a slash in a project's name does not start another. */
const withId = (id: RouteId, value: string): string => path(id).replace(/\{(?:id|name)\}/, () => encodeURIComponent(value))

const HEADERS = { accept: 'application/json', 'content-type': 'application/json' }

/** A failed answer as the pages show it: the contract's reason code and the HTTP status (0 when no answer came). */
async function failure(r: Response, signal?: AbortSignal): Promise<Failure> {
  const body: Partial<ErrorBody> | null = await r.json().catch(() => null)
  // A cancel that came while the body was being read: its answer is not the caller's any more, whatever it said.
  if (signal?.aborted) throw superseded()
  const code = body?.error?.code ?? `http_${r.status}`
  // Only an invalid account carries its phrase: the form matches it against a fixed table and never shows it.
  const message = code === 'invalid_account' && typeof body?.error?.message === 'string' && body.error.message.length <= 200 ? body.error.message : undefined
  const wait = retryAfter(r)
  return { code, status: r.status, ...(message === undefined ? {} : { message }), ...(wait === null ? {} : { retry_after_s: wait }) }
}

/** `Retry-After` in whole seconds, the one form the gateway writes; anything else says nothing. */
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

/** An answer the gateway meant as success but that is not JSON (a proxy page, a cut body) is a bad answer, not a crash. A body cut by a cancel is no answer at all. */
const jsonOf = async (r: Response, signal?: AbortSignal): Promise<unknown> => {
  let body: unknown
  try {
    body = await r.json()
  } catch {
    throw signal?.aborted ? superseded() : badAnswer(r.status)
  }
  // The body that finished after the cancel is no answer either: it must not end or confirm a session.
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

/** The answer of a completed call as the caller needs it: `check` throws a bad answer for a 200 that names another account, session or result than the request did. */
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

/** A POST that only reads (the login status): it settles like a read, so an answer from before a hold or a sign-out is dropped. */
const postRead = <T>(url: string, spec: Spec, body: unknown, opts?: ReadOptions, check?: Check<T>): Promise<T> => {
  const s = stamp()
  return settleRead(s, trackNormal(async () => checked(expectShape<T>(await readPost(url, body, opts?.signal), spec), check)))
}

/** A 200 for an account write is an applied write of the account asked for; anything else is no answer the page can act on. */
const appliedFor =
  (account: string): Check<WriteResult> =>
  (a) => {
    if (a.result !== 'applied' || a.account !== account) throw badAnswer()
  }
/** A detail answer belongs to the account asked for: a page binds its writes to the id the answer carries. */
const detailOf =
  (id: string): Check<AccountDetail> =>
  (a) => {
    if (a.id !== id) throw badAnswer()
  }
/** An event answer belongs to the event asked for. */
const eventOf =
  (id: string): Check<EventDetail> =>
  (a) => {
    if (a.event.id !== id) throw badAnswer()
  }
/** A new token is the one asked for, and its plaintext is a management token. */
const tokenNamed =
  (name: string): Check<CreateMyTokenResult> =>
  (a) => {
    if (!a.token.startsWith('gwa_') || a.item.name !== name) throw badAnswer()
  }
/** A revocation answers for the token it was asked to end. */
const revokedFor =
  (id: string): Check<RevokeMyTokenResult> =>
  (a) => {
    if (a.result !== 'revoked' || a.id !== id) throw badAnswer()
  }
/** An answer names the user, key or call it was asked about. */
const identified =
  <T extends { id: string }>(id: string): Check<T> =>
  (a) => {
    if (a.id !== id) throw badAnswer()
  }
/** An answer names the group or project it was asked about. */
const named =
  <T extends { name: string }>(name: string): Check<T> =>
  (a) => {
    if (a.name !== name) throw badAnswer()
  }
/** A write that ends something says so, for the thing it was asked to end. */
const ended =
  <T extends { result: string }>(result: T['result'], of: Check<T>): Check<T> =>
  (a) => {
    of(a)
    if (a.result !== result) throw badAnswer()
  }
/** A membership answer is about the pair asked for. */
const membership =
  (body: ProjectMemberBody, result: ProjectMemberResult['result']): Check<ProjectMemberResult> =>
  (a) => {
    if (a.user_id !== body.user_id || a.project !== body.project || a.result !== result) throw badAnswer()
  }
/** A new secret belongs to the key asked for, and is a gateway key. */
const issued =
  <T extends { key: string; item: object }>(of: Check<T['item']>): Check<T> =>
  (a) => {
    if (!a.key.startsWith('gwk_')) throw badAnswer()
    of(a.item)
  }
/** A login answer belongs to the session asked about. */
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
const TOKEN: Spec = { id: 'string', prefix: 'string', name: 'string', permissions: 'array', created_at: 'string', expires_at: 'nullable-string', status: 'string' }

const USER: Spec = { id: 'string', username: 'string', role: 'string', status: 'string', groups: 'array', projects: 'array' }
const GROUP: Spec = { name: 'string', description: 'string', source_access: 'object', model_access: 'object', members: 'array' }
const PROJECT: Spec = { name: 'string', origin: 'string', members: 'array', models: 'nullable-array', accounts: 'nullable-array' }
const MY_PROJECT: Spec = { name: 'string', is_personal: 'boolean', origin: 'string', models: 'nullable-array', own_summary: 'nullable-object' }
const KEY: Spec = { id: 'string', name: 'string', owner_id: 'string', parent_id: 'nullable-string', bound_project: 'nullable-string', projects: 'array', model_access: 'nullable-object', source_access: 'nullable-object', allowed_cidrs: 'array', status: 'string' }
const ENDED_KEY: Spec = { id: 'string', result: 'string' }
const ENDED_NAME: Spec = { name: 'string', result: 'string' }
const MEMBER: Spec = { user_id: 'string', project: 'string', result: 'string' }

const query = (base: string, qs: string): string => (qs ? `${base}?${qs}` : base)

/** The contract's routes, one method each. */
export const routes: AdminApi = {
  status: (o) => get<Status>(path('status'), STATUS, o),
  config: (o) => get<Config>(path('config'), CONFIG, o),
  plugins: (o) => get<Plugins>(path('plugins'), { slots: 'array' }, o),
  capabilities: async (o) => readCapabilities(await get<unknown>(path('capabilities'), {}, o)),
  accounts: (o) => get<AccountsAnswer>(path('accounts'), { snapshot_at: 'string', discovery_storage: 'string', accounts: 'array' }, o),
  account: async (id, o) => readAccountDetail(await get<AccountDetail>(withId('account', id), { id: 'string', state: 'string', file_status: 'string', snapshot_at: 'string' }, o, detailOf(id))),
  presets: async (o) => readPresets(await get<components['schemas']['Presets']>(path('presets'), PRESETS, o)),
  counters: (o) => get<Counters>(path('counters'), { counters: 'array' }, o),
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
  clearCooldown: (body) => post<ClearCooldown>(path('clear_cooldown'), { account: 'string', cleared: { account_cooldown: 'boolean', model_cooldowns: 'number' }, remaining: 'object' }, body),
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
  disableKey: (body) => post<DisableKeyResult>(path('disable_key'), ENDED_KEY, body, ended('disabled', identified(body.id))),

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
  disableMyKey: (body) => post<DisableKeyResult>(path('disable_my_key'), ENDED_KEY, body, ended('disabled', identified(body.id))),
}

/**
 * The browser's own routes start, end or replace a session, so they are not
 * tracked as ordinary requests: a ban here is about signing in or about one
 * password, never about the reads of the page behind.
 */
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

/** The session check the page itself sent, before its scripts were read (index.html). */
export interface PageCheck {
  /** When it was sent, by the page's clock. */
  at: number
  answer: Promise<Response>
}
let pageCheck: PageCheck | null = null
/** Hands that check to the first probe of this load. Called once, as the console starts; without it every probe sends its own request. */
export const adoptPageCheck = (check: PageCheck | undefined): void => {
  pageCheck = check ?? null
}
/** Its answer, for one probe only: the first, while nothing is known of the session yet, and no older than an answer may be. */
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

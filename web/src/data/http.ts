// The production backend: the management API over HTTP. Every contract route
// the console calls is one method of `routes`, typed from the contract, and
// every request and answer goes out and comes back through here: this is the
// only file that sends requests to /admin/v1. Ordinary requests go through
// the session's tracker, so a 401 ends the session once; the poll module
// decides what a ban or a stale answer does.

import { callsQueryString, checkedEventId, eventsQueryString, statsQueryString, type AdminApi, type CallDetail, type ReadOptions, type SessionApi } from './api'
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
  toWireDefinition,
  toWirePatch,
  toWireSettings,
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
} as const
type RouteId = keyof typeof routeTable
const path = (id: RouteId): string => routeTable[id].path
/** A templated path with its one identifier encoded once. */
const withId = (id: RouteId, value: string): string => path(id).replace('{id}', encodeURIComponent(value))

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
  createAccount: (body) => post<WriteResult>(path('create_account'), WRITE, { ...body, definition: toWireDefinition(body.definition) }, appliedFor(body.account)),
  updateAccount: (body) => post<WriteResult>(path('update_account'), WRITE, { ...body, patch: toWirePatch(body.patch) }, appliedFor(body.account)),
  deleteAccount: (body) => post<DeleteResult>(path('delete_account'), WRITE, body, appliedFor(body.account)),
  startCodexLogin: (body) =>
    post<CodexLoginStarted>(path('codex_login_start'), LOGIN_STARTED, body.settings === undefined ? body : { ...body, settings: toWireSettings(body.settings) }),
  startCodexRelogin: (body) => post<CodexLoginStarted>(path('codex_login_relogin'), LOGIN_STARTED, body),
  codexLoginStatus: (body, o) => postRead<CodexLoginStatus>(path('codex_login_status'), LOGIN_SESSION, body, o, sessionFor(body.session)),
  cancelCodexLogin: (body) => post<CodexLoginStatus>(path('codex_login_cancel'), LOGIN_SESSION, body, sessionFor(body.session)),
  myTokens: (o) => get<MyTokensAnswer>(path('my_tokens'), { tokens: 'array' }, o),
  createMyToken: (body) => post<CreateMyTokenResult>(path('create_my_token'), { token: 'string', item: TOKEN }, body, tokenNamed(body.name)),
  revokeMyToken: (body) => post<RevokeMyTokenResult>(path('revoke_my_token'), { id: 'string', result: 'string' }, body, revokedFor(body.id)),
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

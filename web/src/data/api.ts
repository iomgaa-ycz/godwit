// The management API as the console calls it: one method per contract route,
// and the builders that turn arguments into a query string. A builder passes
// only the keys the route's query allows and drops empty values, so no page
// can send a parameter the route does not know.

import type { components } from '../api/generated/openapi'
import type {
  AccountBody,
  AccountDetailView,
  AccountsAnswer,
  BootstrapBody,
  CallsAnswer,
  CallsQuery,
  CallsStatsView,
  Capabilities,
  ChangeKeyAccessBody,
  ChangePasswordBody,
  ChangeUserRoleBody,
  ClearCooldown,
  CodexLoginStarted,
  CodexLoginStatus,
  CodexReloginBody,
  CodexStartBody,
  Config,
  Counters,
  CreateAccountBody,
  CreateGroupBody,
  CreateKeyBody,
  CreateMyKeyBody,
  CreateMyTokenBody,
  CreateMyTokenResult,
  CreateProjectBody,
  CreateUserBody,
  DeleteGroupBody,
  DeleteGroupResult,
  DeleteProjectBody,
  DeleteProjectResult,
  DeleteResult,
  DeriveKeyBody,
  DeriveMyKeyBody,
  DisableKeyBody,
  DisableKeyResult,
  DisableMyKeyBody,
  DisableUserBody,
  DisableUserResult,
  EnableUserBody,
  EventDetail,
  EventsAnswer,
  EventsQuery,
  IssuedKey,
  IssuedMyKey,
  MyCallDetail,
  MyCallsAnswer,
  MyCallsQuery,
  MyCallsStatsAnswer,
  MyKeyDetail,
  MyKeysAnswer,
  MyKeysQuery,
  MyProject,
  MyProjectsAnswer,
  MySourcesAnswer,
  MyStatsQuery,
  MyTokensAnswer,
  NarrowMyKeyBody,
  Plugins,
  PresetsView,
  ProjectMemberBody,
  ProjectMemberResult,
  RefreshModels,
  Reload,
  ResetUserPasswordBody,
  Restore,
  RevokeMyTokenBody,
  RevokeMyTokenResult,
  RotateKeyBody,
  RotateMyKeyBody,
  SessionBody,
  SignInBody,
  StatsQuery,
  Status,
  TeamGroup,
  TeamGroupsAnswer,
  TeamKey,
  TeamKeysAnswer,
  TeamKeysQuery,
  TeamProject,
  TeamProjectsAnswer,
  TeamUser,
  TeamUsersAnswer,
  UpdateAccountBody,
  UpdateGroupBody,
  UpdateProjectBody,
  UserAccessBody,
  WriteResult,
} from './contract'

export type CallDetail = components['schemas']['CallDetail']
export type { CallsQuery, EventsQuery, MyCallsQuery, MyKeysQuery, MyStatsQuery, StatsQuery, TeamKeysQuery }

export interface ReadOptions {
  signal?: AbortSignal
}

/** One method per contract route. Reads take an abort signal; writes never repeat themselves. */
export interface AdminApi {
  status(opts?: ReadOptions): Promise<Status>
  config(opts?: ReadOptions): Promise<Config>
  plugins(opts?: ReadOptions): Promise<Plugins>
  capabilities(opts?: ReadOptions): Promise<Capabilities>
  accounts(opts?: ReadOptions): Promise<AccountsAnswer>
  account(id: string, opts?: ReadOptions): Promise<AccountDetailView>
  presets(opts?: ReadOptions): Promise<PresetsView>
  counters(opts?: ReadOptions): Promise<Counters>
  calls(query: CallsQuery, opts?: ReadOptions): Promise<CallsAnswer>
  callsStats(query: StatsQuery, opts?: ReadOptions): Promise<CallsStatsView>
  call(id: string, opts?: ReadOptions): Promise<CallDetail>
  events(query: EventsQuery, opts?: ReadOptions): Promise<EventsAnswer>
  event(id: string, opts?: ReadOptions): Promise<EventDetail>
  clearCooldown(body: AccountBody): Promise<ClearCooldown>
  restore(body: AccountBody): Promise<Restore>
  refreshModels(body: AccountBody): Promise<RefreshModels>
  reload(): Promise<Reload>
  createAccount(body: CreateAccountBody): Promise<WriteResult>
  updateAccount(body: UpdateAccountBody): Promise<WriteResult>
  deleteAccount(body: AccountBody): Promise<DeleteResult>
  startCodexLogin(body: CodexStartBody): Promise<CodexLoginStarted>
  startCodexRelogin(body: CodexReloginBody): Promise<CodexLoginStarted>
  /** A read sent as a POST: it settles like a read and can be aborted. */
  codexLoginStatus(body: SessionBody, opts?: ReadOptions): Promise<CodexLoginStatus>
  cancelCodexLogin(body: SessionBody): Promise<CodexLoginStatus>
  myTokens(opts?: ReadOptions): Promise<MyTokensAnswer>
  /** The answer carries the token's plaintext, the only time it is ever told: the caller shows it once and keeps it nowhere. */
  createMyToken(body: CreateMyTokenBody): Promise<CreateMyTokenResult>
  revokeMyToken(body: RevokeMyTokenBody): Promise<RevokeMyTokenResult>

  teamUsers(opts?: ReadOptions): Promise<TeamUsersAnswer>
  teamUser(id: string, opts?: ReadOptions): Promise<TeamUser>
  createUser(body: CreateUserBody): Promise<TeamUser>
  changeUserRole(body: ChangeUserRoleBody): Promise<TeamUser>
  resetUserPassword(body: ResetUserPasswordBody): Promise<TeamUser>
  enableUser(body: EnableUserBody): Promise<TeamUser>
  disableUser(body: DisableUserBody): Promise<DisableUserResult>
  changeUserAccess(body: UserAccessBody): Promise<TeamUser>
  teamGroups(opts?: ReadOptions): Promise<TeamGroupsAnswer>
  teamGroup(name: string, opts?: ReadOptions): Promise<TeamGroup>
  createGroup(body: CreateGroupBody): Promise<TeamGroup>
  updateGroup(body: UpdateGroupBody): Promise<TeamGroup>
  deleteGroup(body: DeleteGroupBody): Promise<DeleteGroupResult>
  teamProjects(opts?: ReadOptions): Promise<TeamProjectsAnswer>
  teamProject(name: string, opts?: ReadOptions): Promise<TeamProject>
  createProject(body: CreateProjectBody): Promise<TeamProject>
  updateProject(body: UpdateProjectBody): Promise<TeamProject>
  deleteProject(body: DeleteProjectBody): Promise<DeleteProjectResult>
  grantProjectMember(body: ProjectMemberBody): Promise<ProjectMemberResult>
  revokeProjectMember(body: ProjectMemberBody): Promise<ProjectMemberResult>
  teamKeys(query: TeamKeysQuery, opts?: ReadOptions): Promise<TeamKeysAnswer>
  teamKey(id: string, opts?: ReadOptions): Promise<TeamKey>
  /** The answers of createKey, deriveKey and rotateKey, and of their `My` twins, carry the key's plaintext, the only time it is ever told: the caller shows it once and keeps it nowhere. */
  createKey(body: CreateKeyBody): Promise<IssuedKey>
  deriveKey(body: DeriveKeyBody): Promise<IssuedKey>
  rotateKey(body: RotateKeyBody): Promise<IssuedKey>
  changeKeyAccess(body: ChangeKeyAccessBody): Promise<TeamKey>
  disableKey(body: DisableKeyBody): Promise<DisableKeyResult>

  mySources(opts?: ReadOptions): Promise<MySourcesAnswer>
  myProjects(opts?: ReadOptions): Promise<MyProjectsAnswer>
  myProject(name: string, opts?: ReadOptions): Promise<MyProject>
  myCalls(query: MyCallsQuery, opts?: ReadOptions): Promise<MyCallsAnswer>
  myCallsStats(query: MyStatsQuery, opts?: ReadOptions): Promise<MyCallsStatsAnswer>
  myCall(id: string, opts?: ReadOptions): Promise<MyCallDetail>
  myKeys(query: MyKeysQuery, opts?: ReadOptions): Promise<MyKeysAnswer>
  myKey(id: string, opts?: ReadOptions): Promise<MyKeyDetail>
  createMyKey(body: CreateMyKeyBody): Promise<IssuedMyKey>
  deriveMyKey(body: DeriveMyKeyBody): Promise<IssuedMyKey>
  rotateMyKey(body: RotateMyKeyBody): Promise<IssuedMyKey>
  narrowMyKey(body: NarrowMyKeyBody): Promise<MyKeyDetail>
  disableMyKey(body: DisableMyKeyBody): Promise<DisableKeyResult>
}

/** The browser's own routes: they start, end or replace a session, so the session decides what their answers mean. */
export interface SessionApi {
  bootstrap(body: BootstrapBody): Promise<void>
  signIn(body: SignInBody): Promise<void>
  changeMyPassword(body: ChangePasswordBody): Promise<void>
  signOut(): Promise<void>
  probeSession(): Promise<Capabilities>
  confirmSession(): Promise<Capabilities>
}

export type RawQuery = Record<string, string | number | boolean | null | undefined>

const COMMON_FILTERS = [
  'period', 'start_time', 'end_time', 'call_id', 'project', 'declared_project', 'key_id', 'session', 'call_kind', 'protocol', 'ingress', 'policy', 'policy_source', 'deadline_source',
  'model', 'candidate_model', 'account', 'adapter', 'outcome', 'reason', 'code', 'stop', 'category', 'mark', 'admission', 'skip_reason', 'segment', 'status', 'upstream_status',
  'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'code_missing', 'event', 'event_impact',
] as const

export const CALLS_KEYS: readonly string[] = [...COMMON_FILTERS, 'phase', 'measure', 'sort_by', 'order', 'offset', 'limit']
export const STATS_KEYS: readonly string[] = [...COMMON_FILTERS, 'dimension', 'while_full']

/** What a member's own call routes do not know: another account's name, and the pool's events. */
const ADMIN_FILTERS: ReadonlySet<string> = new Set(['account', 'adapter', 'event', 'event_impact', 'skip_reason', 'while_full'])
export const MY_CALLS_KEYS: readonly string[] = CALLS_KEYS.filter((k) => !ADMIN_FILTERS.has(k))
export const MY_STATS_KEYS: readonly string[] = STATS_KEYS.filter((k) => !ADMIN_FILTERS.has(k))
export const MY_DIMENSIONS = ['project', 'declared_project', 'model', 'key_id', 'policy', 'policy_source', 'outcome', 'code', 'category'] as const

export const WINDOW_KEYS = ['period', 'start_time', 'end_time'] as const

/** `key=value` pairs in key order, each side percent-encoded once. */
const encode = (pairs: [string, string][]): string => pairs.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`).join('&')

/** The local rejection of a request the gateway would answer with a 400; nothing goes out. */
const refuse = (): never => {
  throw { code: 'bad_request', status: 0, local: true }
}

/** A limit outside 1 to 500, or a negative or fractional offset. */
const badPage = (limit: string | undefined, offset: string | undefined): boolean =>
  (limit !== undefined && !(Number.isInteger(Number(limit)) && Number(limit) >= 1 && Number(limit) <= 500)) || (offset !== undefined && !(Number.isSafeInteger(Number(offset)) && Number(offset) >= 0))

/**
 * The query of a route: allowed keys only, empty strings, nulls and `false`
 * dropped (`false` is never sent; the contract reads it as "explicitly not"),
 * the first of a duplicate kept. Throws a local rejection for the combinations
 * the gateway would answer with 400, so nothing wrong goes out.
 */
export function buildQuery(allowed: readonly string[], raw: RawQuery, route: 'calls' | 'calls_stats'): string {
  const pairs: [string, string][] = []
  for (const key of allowed) {
    const v = raw[key]
    if (v === undefined || v === null || v === '' || v === false) continue
    pairs.push([key, v === true ? 'true' : String(v)])
  }
  const has = (k: string): boolean => pairs.some(([key]) => key === k)
  const get = (k: string): string | undefined => pairs.find(([key]) => key === k)?.[1]
  if (has('period') && (has('start_time') || has('end_time'))) refuse()
  if (has('code') && has('code_missing')) refuse()
  if (get('event') === 'none' && has('event_impact')) refuse()
  if (has('measure') !== (get('sort_by') === 'usage')) refuse()
  if (route === 'calls') {
    const running = get('segment') === 'running'
    if (has('phase') && !running) refuse()
    if (running && (has('period') || has('start_time') || has('end_time'))) refuse()
    if (badPage(get('limit'), get('offset'))) refuse()
  } else if (get('segment') === 'running') refuse()
  return encode(pairs)
}

export const callsQueryString = (q: CallsQuery): string => buildQuery(CALLS_KEYS, q, 'calls')
export const statsQueryString = (q: StatsQuery): string => buildQuery(STATS_KEYS, q, 'calls_stats')
export const myCallsQueryString = (q: MyCallsQuery): string => buildQuery(MY_CALLS_KEYS, q, 'calls')
/** Grouping by account or adapter is not a member's to ask: refused here as the gateway would. */
export const myStatsQueryString = (q: MyStatsQuery): string =>
  q.dimension !== undefined && !(MY_DIMENSIONS as readonly string[]).includes(q.dimension) ? refuse() : buildQuery(MY_STATS_KEYS, q, 'calls_stats')

/** The key lists' own keys; `include_archived=false` is what leaving it out means, so it is left out. */
const listQuery = (raw: RawQuery, keys: readonly string[]): string =>
  encode(keys.flatMap((k): [string, string][] => (raw[k] === undefined || raw[k] === null || raw[k] === '' || raw[k] === false ? [] : [[k, String(raw[k])]])))
export const teamKeysQueryString = (q: TeamKeysQuery): string => listQuery(q, ['owner', 'include_archived'])
export const myKeysQueryString = (q: MyKeysQuery): string => listQuery(q, ['include_archived'])

export const EVENT_KINDS = ['quota_exhausted', 'rate_limited', 'upstream_down', 'credential_locked', 'slow_first_token'] as const
const EVENTS_KEYS = ['account', 'model', 'project', 'ongoing', 'kind', 'period', 'start_time', 'end_time', 'sort_by', 'order', 'offset', 'limit'] as const
const EVENT_ID = new RegExp(`^ev-(${EVENT_KINDS.join('|')})-[0-9]{13}-[0-9a-f]{32}$`)

/** An event ID as the gateway writes it; anything else is refused before a request goes out. */
export const isEventId = (id: string): boolean => EVENT_ID.test(id)

/** The ID itself, or a local refusal: the gateway would answer such an ID with a 400. */
export const checkedEventId = (id: string): string => (isEventId(id) ? id : refuse())

/**
 * The query of the event list: the route's own keys, `false` kept (`ongoing=false` means finished events),
 * `period` and an explicit span both allowed (the period wins). A kind list longer than five, with an unknown
 * kind or an empty item, a limit outside 1 to 500, a negative or fractional offset and a sort the route does
 * not know are refused locally, as the gateway would refuse them.
 */
export function eventsQueryString(raw: EventsQuery): string {
  const pairs: [string, string][] = []
  for (const key of EVENTS_KEYS) {
    const v = raw[key]
    if (v === undefined || v === null || v === '') continue
    pairs.push([key, String(v)])
  }
  const get = (k: string): string | undefined => pairs.find(([key]) => key === k)?.[1]
  const kind = get('kind')
  if (kind !== undefined) {
    const items = kind.split(',')
    if (items.length > EVENT_KINDS.length || items.some((i) => !(EVENT_KINDS as readonly string[]).includes(i))) refuse()
  }
  if (badPage(get('limit'), get('offset'))) refuse()
  const sort = get('sort_by')
  if (sort !== undefined && sort !== 'start' && sort !== 'end') refuse()
  const order = get('order')
  if (order !== undefined && order !== 'asc' && order !== 'desc') refuse()
  return encode(pairs)
}

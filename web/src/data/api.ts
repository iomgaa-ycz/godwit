import type { components } from '../api/generated/openapi'
import type {
  AccountBody,
  AccountDetailView,
  AccountsAnswer,
  BootstrapBody,
  Budget,
  BudgetIdBody,
  BudgetsAnswer,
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
  CreateBudgetBody,
  CreateGroupBody,
  CreateKeyBody,
  CreateMyBudgetBody,
  CreateMyKeyBody,
  CreateMyTokenBody,
  CreateMyTokenResult,
  CreateProjectBody,
  CreateUserBody,
  DeleteBudgetResult,
  DeleteGroupBody,
  DeleteGroupResult,
  DeletePriceOverrideBody,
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
  MyBudgetsAnswer,
  MyCallDetail,
  MyCallsAnswer,
  MyCallsQuery,
  MyCallsStatsAnswer,
  MyKeyDetail,
  MyKeysAnswer,
  MyKeysQuery,
  MyOwnBudget,
  MyProject,
  MyProjectsAnswer,
  MySourcesAnswer,
  MyStatsQuery,
  MyTokensAnswer,
  NarrowMyKeyBody,
  Plugins,
  PresetsView,
  PriceOverrideResult,
  Pricing,
  ProjectMemberBody,
  ProjectMemberResult,
  RefreshModels,
  Reload,
  ResetBreaker,
  ResetUserPasswordBody,
  Restore,
  RevokeMyTokenBody,
  RevokeMyTokenResult,
  RotateKeyBody,
  RotateMyKeyBody,
  SessionBody,
  SetPriceOverrideBody,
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
  UpdateBudgetBody,
  UpdateGroupBody,
  UpdateMyBudgetBody,
  UpdateProjectBody,
  UserAccessBody,
  WriteResult,
} from './contract'

export type CallDetail = components['schemas']['CallDetail']
export type { CallsQuery, EventsQuery, MyCallsQuery, MyKeysQuery, MyStatsQuery, StatsQuery, TeamKeysQuery }

export interface ReadOptions {
  signal?: AbortSignal
}

export type EventBytes = ReadableStream<Uint8Array>

export interface AdminApi {
  status(opts?: ReadOptions): Promise<Status>
  config(opts?: ReadOptions): Promise<Config>
  plugins(opts?: ReadOptions): Promise<Plugins>
  capabilities(opts?: ReadOptions): Promise<Capabilities>
  accounts(opts?: ReadOptions): Promise<AccountsAnswer>
  account(id: string, opts?: ReadOptions): Promise<AccountDetailView>
  presets(opts?: ReadOptions): Promise<PresetsView>
  counters(opts?: ReadOptions): Promise<Counters>
  pricing(opts?: ReadOptions): Promise<Pricing>
  setPriceOverride(body: SetPriceOverrideBody): Promise<PriceOverrideResult>
  deletePriceOverride(body: DeletePriceOverrideBody): Promise<PriceOverrideResult>
  calls(query: CallsQuery, opts?: ReadOptions): Promise<CallsAnswer>
  callsStats(query: StatsQuery, opts?: ReadOptions): Promise<CallsStatsView>
  call(id: string, opts?: ReadOptions): Promise<CallDetail>
  events(query: EventsQuery, opts?: ReadOptions): Promise<EventsAnswer>
  event(id: string, opts?: ReadOptions): Promise<EventDetail>
  liveStream(opts?: ReadOptions): Promise<EventBytes>
  clearCooldown(body: AccountBody): Promise<ClearCooldown>
  resetBreaker(body: AccountBody): Promise<ResetBreaker>
  restore(body: AccountBody): Promise<Restore>
  refreshModels(body: AccountBody): Promise<RefreshModels>
  reload(): Promise<Reload>
  createAccount(body: CreateAccountBody): Promise<WriteResult>
  updateAccount(body: UpdateAccountBody): Promise<WriteResult>
  deleteAccount(body: AccountBody): Promise<DeleteResult>
  startCodexLogin(body: CodexStartBody): Promise<CodexLoginStarted>
  startCodexRelogin(body: CodexReloginBody): Promise<CodexLoginStarted>
  codexLoginStatus(body: SessionBody, opts?: ReadOptions): Promise<CodexLoginStatus>
  cancelCodexLogin(body: SessionBody): Promise<CodexLoginStatus>
  myTokens(opts?: ReadOptions): Promise<MyTokensAnswer>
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
  createKey(body: CreateKeyBody): Promise<IssuedKey>
  deriveKey(body: DeriveKeyBody): Promise<IssuedKey>
  rotateKey(body: RotateKeyBody): Promise<IssuedKey>
  changeKeyAccess(body: ChangeKeyAccessBody): Promise<TeamKey>
  disableKey(body: DisableKeyBody): Promise<DisableKeyResult>
  budgets(opts?: ReadOptions): Promise<BudgetsAnswer>
  createBudget(body: CreateBudgetBody): Promise<Budget>
  updateBudget(body: UpdateBudgetBody): Promise<Budget>
  deleteBudget(body: BudgetIdBody): Promise<DeleteBudgetResult>
  resetBudget(body: BudgetIdBody): Promise<Budget>

  myLiveStream(opts?: ReadOptions): Promise<EventBytes>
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
  myBudgets(opts?: ReadOptions): Promise<MyBudgetsAnswer>
  createMyBudget(body: CreateMyBudgetBody): Promise<MyOwnBudget>
  updateMyBudget(body: UpdateMyBudgetBody): Promise<MyOwnBudget>
  deleteMyBudget(body: BudgetIdBody): Promise<DeleteBudgetResult>
  resetMyBudget(body: BudgetIdBody): Promise<MyOwnBudget>
}

export const fetchPricing = (api: AdminApi, opts?: ReadOptions): Promise<Pricing> => api.pricing(opts)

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
  'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'code_missing', 'event', 'event_impact', 'pricing_status', 'cost_missing', 'list_unpriced',
] as const

export const CALLS_KEYS: readonly string[] = [...COMMON_FILTERS, 'phase', 'measure', 'sort_by', 'order', 'offset', 'limit']
export const STATS_KEYS: readonly string[] = [...COMMON_FILTERS, 'dimension', 'while_full']

const ADMIN_FILTERS: ReadonlySet<string> = new Set(['account', 'adapter', 'event', 'event_impact', 'skip_reason', 'while_full', 'pricing_status'])
export const MY_CALLS_KEYS: readonly string[] = CALLS_KEYS.filter((k) => !ADMIN_FILTERS.has(k))
export const MY_STATS_KEYS: readonly string[] = STATS_KEYS.filter((k) => !ADMIN_FILTERS.has(k))
export const MY_DIMENSIONS = ['project', 'declared_project', 'model', 'key_id', 'policy', 'policy_source', 'outcome', 'code', 'category'] as const

export const WINDOW_KEYS = ['period', 'start_time', 'end_time'] as const

const encode = (pairs: [string, string][]): string => pairs.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`).join('&')

const refuse = (): never => {
  throw { code: 'bad_request', status: 0, local: true }
}

const badPage = (limit: string | undefined, offset: string | undefined): boolean =>
  (limit !== undefined && !(Number.isInteger(Number(limit)) && Number(limit) >= 1 && Number(limit) <= 500)) || (offset !== undefined && !(Number.isSafeInteger(Number(offset)) && Number(offset) >= 0))

const EITHER_WAY: ReadonlySet<string> = new Set(['cost_missing', 'list_unpriced'])

export function buildQuery(allowed: readonly string[], raw: RawQuery, route: 'calls' | 'calls_stats'): string {
  const pairs: [string, string][] = []
  for (const key of allowed) {
    const v = raw[key]
    if (v === undefined || v === null || v === '' || (v === false && !EITHER_WAY.has(key))) continue
    pairs.push([key, String(v)])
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
export const myStatsQueryString = (q: MyStatsQuery): string =>
  q.dimension !== undefined && !(MY_DIMENSIONS as readonly string[]).includes(q.dimension) ? refuse() : buildQuery(MY_STATS_KEYS, q, 'calls_stats')

const listQuery = (raw: RawQuery, keys: readonly string[]): string =>
  encode(keys.flatMap((k): [string, string][] => (raw[k] === undefined || raw[k] === null || raw[k] === '' || raw[k] === false ? [] : [[k, String(raw[k])]])))
export const teamKeysQueryString = (q: TeamKeysQuery): string => listQuery(q, ['owner', 'include_archived'])
export const myKeysQueryString = (q: MyKeysQuery): string => listQuery(q, ['include_archived'])

export const EVENT_KINDS = ['quota_exhausted', 'rate_limited', 'upstream_down', 'credential_locked', 'slow_first_token'] as const
const EVENTS_KEYS = ['account', 'model', 'project', 'ongoing', 'kind', 'period', 'start_time', 'end_time', 'sort_by', 'order', 'offset', 'limit'] as const
const EVENT_ID = new RegExp(`^ev-(${EVENT_KINDS.join('|')})-[0-9]{13}-[0-9a-f]{32}$`)

export const isEventId = (id: string): boolean => EVENT_ID.test(id)

export const checkedEventId = (id: string): string => (isEventId(id) ? id : refuse())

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

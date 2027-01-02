import type { components, operations } from '../api/generated/openapi'

type S = components['schemas']
type Json<O extends keyof operations> = operations[O] extends { responses: { 200: { content: { 'application/json': infer R } } } } ? R : never

export type OpenObject = { [key: string]: unknown }

export type Status = S['Status']
export type Config = S['Config']
export type Plugins = S['Plugins']
export type Pricing = S['Pricing']
export type PricingModel = S['PricingModel']
export type Price = S['Price']
export type PricingRate = S['PricingRate']
export type PriceSource = NonNullable<S['PricingAccount']['price_source']>
export type PriceOverride = S['PriceOverride']
export type AccountRate = S['AccountRate']
export type SetPriceOverrideBody = S['SetPriceOverrideRequest']
export type DeletePriceOverrideBody = S['DeletePriceOverrideRequest']
export type PriceOverrideResult = S['PriceOverrideResult']
export interface Capabilities {
  initialized: boolean
  authenticated: boolean
  must_change_password: boolean
  actor: CapabilitiesActor | null
  features: CapabilitiesFeatures
  permissions: CapabilityPermission[]
}
export type CapabilitiesActor = S['CapabilitiesActor']
export type CapabilitiesFeatures = S['CapabilitiesFeatures']
export type CapabilityPermission = S['CapabilitiesPermission']
export type Counters = S['Counters']
export type AccountsAnswer = S['Accounts']
export type AccountRow = S['Account']
export type AccountDetail = S['AccountDetail']
export type Discovery = S['Discovery']
export type Quota = S['Quota']
export type RefreshModels = S['RefreshModels']
export type ClearCooldown = S['ClearCooldown']
export type ResetBreaker = S['ResetBreaker']
export type Restore = S['Restore']
export type Reload = S['Reload']
export type ReloadSource = S['ReloadSource']
export type WriteResult = S['WriteResult']
export type CodexLoginStarted = S['CodexLoginStarted']
export type CodexLoginStatus = S['CodexLoginStatus']
export type PolicyTable = S['PolicyTable']
export type FailureRule = S['FailureRule']
export type CallsAnswer = S['CallsAnswer']
export type RateFields = Pick<CallsAnswer, 'currency' | 'display_currency' | 'display_rate' | 'display_rate_source' | 'display_rate_at' | 'display_rate_stale'>
export type CallsWindow = S['CallsWindow']
export type CallRow = S['CallRow']
export type CallPathItem = S['CallPathItem']
export type CallAttemptRecord = S['CallAttemptRecord']
export type CallWaitRecord = S['CallWaitRecord']
export type CallSkipRecord = S['CallSkipRecord']
export type CallSummaries = S['CallSummaries']
export type StatsMetrics = S['StatsMetrics']
export type StatsBucket = S['StatsBucket']
export type StatsGroup = S['StatsGroup']
type StatsAmount = 'cost_micros' | 'list_cost_micros' | 'failed_cost_micros' | 'blocked_cost_micros' | 'unpriced_calls' | 'list_unpriced_calls' | 'cost_missing_calls'
export type CountBucket = Omit<StatsBucket, StatsAmount>
export type CountGroup = Omit<StatsGroup, StatsAmount | 'buckets'> & { buckets: CountBucket[] }
export type PoolEvent = S['PoolEvent']
export type EventAccountSpan = S['EventAccountSpan']
export type EventsAnswer = S['EventsAnswer']
export type EventDetail = S['EventDetail']
export type EventImpactGroup = S['EventImpactGroup']
export type EventImpactFilter = S['EventImpactFilter']
export type EventTotals = S['EventTotals']
export type EventsConfig = S['EventsConfig']
export type CallEvent = S['CallEvent']
export type EventKind = PoolEvent['kind']
export type EventImpact = EventImpactGroup['impact']
export type SpanChannel = EventAccountSpan['channel']
export type SignInResult = Json<'sign_in'>
export type SignOutResult = Json<'sign_out'>
export type SignInBody = S['SignInRequest']
export type BootstrapBody = S['BootstrapRequest']
export type BootstrapResult = S['BootstrapResult']
export type ChangePasswordBody = S['ChangePasswordRequest']
export type ChangePasswordResult = S['ChangePasswordResult']
export type AdminToken = S['AdminTokenItem']
export type MyTokensAnswer = S['MyTokensAnswer']
export type CreateMyTokenBody = S['CreateMyTokenRequest']
export type CreateMyTokenResult = S['CreateMyTokenResult']
export type RevokeMyTokenBody = S['RevokeMyTokenRequest']
export type RevokeMyTokenResult = S['RevokeMyTokenResult']
export type DeleteResult = Json<'delete_account'>
export type ErrorBody = S['Error']
export type ErrorCode = ErrorBody['error']['code']

export type Period = '24h' | '7d'
export type AccountBucket = 'normal' | 'resting' | 'attention'
export type AccountState = AccountRow['state']
export type StateReason = NonNullable<AccountRow['state_reason']>
export type PluginSlotName = Plugins['slots'][number]['slot']
export type LoginState = CodexLoginStatus['status']
export type LoginError = NonNullable<CodexLoginStatus['error']>
export type RestoreResult = Restore['result']
export type DiscoveryError = NonNullable<Discovery['last_error']>

export type PresetsView = S['Presets']
export type PresetView = PresetsView['presets'][number]
export type AccountFileView = S['AccountFile']
export type AccountDetailView = AccountDetail
export type StatsTotalView = S['StatsTotal']
export type CallsStatsView = S['CallsStatsAnswer']

export type CreateAccountBody = S['CreateAccountRequest']
export type UpdateAccountBody = S['UpdateAccountRequest']
export type CodexStartBody = S['CodexLoginRequest']
export type CodexReloginBody = S['CodexReloginRequest']
export type AccountBody = S['AccountRequest']
export type SessionBody = S['LoginSessionRequest']

export type CallsQuery = NonNullable<operations['calls']['parameters']['query']>
export type StatsQuery = NonNullable<operations['calls_stats']['parameters']['query']>
export type TeamUser = S['TeamUser']
export type TeamUsersAnswer = S['TeamUsers']
export type CreateUserBody = S['CreateUserRequest']
export type ChangeUserRoleBody = S['ChangeUserRoleRequest']
export type ResetUserPasswordBody = S['UserPasswordRequest']
export type EnableUserBody = S['UserPasswordRequest']
export type DisableUserBody = S['UserIDRequest']
export type DisableUserResult = Json<'disable_user'>
export type UserAccessBody = S['UserAccessRequest']
export type SourceAccess = S['SourceAccess']
export type ModelAccess = S['ModelAccess']

export type TeamGroup = S['TeamGroup']
export type TeamGroupsAnswer = S['TeamGroups']
export type CreateGroupBody = S['CreateGroupRequest']
export type UpdateGroupBody = S['UpdateGroupRequest']
export type DeleteGroupBody = S['NamedRequest']
export type DeleteGroupResult = S['DeleteGroupResult']

export type TeamProject = S['TeamProject']
export type TeamProjectsAnswer = S['TeamProjects']
export type CreateProjectBody = S['ProjectSettingsRequest']
export type UpdateProjectBody = S['UpdateProjectRequest']
export type DeleteProjectBody = S['NamedRequest']
export type DeleteProjectResult = S['DeleteProjectResult']
export type ProjectMemberBody = S['ProjectMemberRequest']
export type ProjectMemberResult = S['GrantMemberResult'] | S['RevokeMemberResult']

export type TeamKey = S['TeamKey']
export type TeamKeysAnswer = S['TeamKeys']
export type TeamKeysQuery = NonNullable<operations['team_keys']['parameters']['query']>
export type IssuedKey = S['IssuedKey']
export type KeyAccessFields = Omit<S['KeyAccessRequest'], 'id'>
export type CreateKeyBody = S['CreateKeyRequest']
export type DeriveKeyBody = S['DeriveKeyRequest']
export type RotateKeyBody = S['KeyIDRequest']
export type ChangeKeyAccessBody = S['KeyAccessRequest']
export type DisableKeyBody = S['KeyIDRequest']
export type DisableKeyResult = S['DisableKeyResult']

export type MySourcesAnswer = S['MySourcesAnswer']
export type MySource = MySourcesAnswer['sources'][number]
export type MyModelCooldown = MySource['model_cooldowns'][number]
export type MyProjectsAnswer = S['MyProjectsAnswer']
export type MyProject = S['MyProject']
export type MyCallsQuery = NonNullable<operations['my_calls']['parameters']['query']>
export type MyCallsAnswer = S['MyCallsAnswer']
export type MyCallRow = S['MyCallRow']
export type MyStatsQuery = NonNullable<operations['my_calls_stats']['parameters']['query']>
export type MyCallsStatsAnswer = S['MyCallsStatsAnswer']
export type MyCallDetail = S['MyCallDetail']
export type MyKeysQuery = NonNullable<operations['my_keys']['parameters']['query']>
export type MyKeysAnswer = S['MyKeysAnswer']
export type MyKeyDetail = S['MyKey']
export type IssuedMyKey = S['IssuedMyKey']
export type CreateMyKeyBody = S['CreateMyKeyRequest']
export type DeriveMyKeyBody = S['DeriveKeyRequest']
export type RotateMyKeyBody = S['KeyIDRequest']
export type NarrowMyKeyBody = S['KeyAccessRequest']
export type DisableMyKeyBody = S['KeyIDRequest']

export type TokenWeights = S['TokenWeights']
export type BudgetCountLog = S['BudgetCountLog']
export type UnpricedModel = S['UnpricedModel']
export type BudgetsAnswer = S['BudgetsAnswer']
export type Budget = S['Budget']
export type MyBudgetsAnswer = S['MyBudgetsAnswer']
export type MyOwnBudget = S['MyOwnBudget']
export type MySharedBudget = S['MySharedBudget']
export type BudgetMetric = Budget['metric']
export type BudgetCycle = Budget['cycle']
export type BudgetProblem = NonNullable<Budget['problem']>
type Defaulted<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>
export type CreateBudgetBody = Defaulted<S['CreateBudgetRequest'], 'enforce' | 'note'>
export type UpdateBudgetBody = S['UpdateBudgetRequest']
export type BudgetIdBody = S['BudgetIDRequest']
export type DeleteBudgetResult = S['DeleteBudgetResult']
export type CreateMyBudgetBody = Defaulted<S['CreateMyBudgetRequest'], 'enforce' | 'note'>
export type UpdateMyBudgetBody = S['UpdateMyBudgetRequest']

export type LivePulse = S['LivePulse']
type Whole<F extends { pulse?: unknown }> = Omit<F, 'pulse'> & { pulse: LivePulse }
export type LiveFlow = Whole<S['LiveFlow']>
export type MyLiveFlow = Whole<S['MyLiveFlow']>
export type LiveFrame = Omit<S['LiveFrame'], 'flows'> & { flows: LiveFlow[] }
export type MyLiveFrame = Omit<S['MyLiveFrame'], 'flows'> & { flows: MyLiveFlow[] }

type Wire = Record<string, string | number | boolean>
export type EventsQuery = NonNullable<operations['events']['parameters']['query']>
export const toCallsQuery = (o: Wire): CallsQuery => o as CallsQuery
export const toStatsQuery = (o: Wire): StatsQuery => o as StatsQuery
export const toMyCallsQuery = (o: Wire): MyCallsQuery => o as MyCallsQuery
export const toMyStatsQuery = (o: Wire): MyStatsQuery => o as MyStatsQuery

export interface BadAnswer {
  code: 'bad_answer'
  status: number
}
export const badAnswer = (status = 200): BadAnswer => ({ code: 'bad_answer', status })

const isObject = (v: unknown): v is OpenObject => typeof v === 'object' && v !== null && !Array.isArray(v)

function openObject(v: unknown): OpenObject {
  if (!isObject(v)) throw badAnswer()
  return v
}

export function readFileSettings(file: Pick<AccountFileView, 'settings'>): OpenObject | null | undefined {
  if (!('settings' in file) || file.settings === undefined) return undefined
  if (file.settings === null) return null
  return openObject(file.settings)
}

export function readPreset(p: PresetView): PresetView {
  return { ...p, settings: openObject(p.settings) }
}

export function readPresets(answer: PresetsView): PresetsView {
  if (!Array.isArray(answer.presets)) throw badAnswer()
  return { presets: answer.presets.map(readPreset) }
}

export const CAPABILITY_PERMISSIONS = new Set<string>([
  'accounts.manage',
  'accounts.read_all',
  'auth.change_own_password',
  'auth.manage_own_tokens',
  'budgets.manage',
  'budgets.read_all',
  'budgets.read_own',
  'calls.read_all',
  'calls.read_own',
  'gateway.read',
  'gateway.reload',
  'keys.manage_all',
  'keys.manage_own',
  'pricing.manage',
  'projects.manage',
  'projects.read_all',
  'projects.read_own',
  'sources.read_scoped',
  'team.manage',
])

const ZERO_FEATURES: CapabilitiesFeatures = {
  ledger: false,
  events: false,
  team: false,
  pricing: false,
  budgets: false,
}

export const SINGLE_ADMIN_CAPABILITIES: Capabilities = {
  initialized: true,
  authenticated: true,
  must_change_password: false,
  actor: null,
  features: {
    ledger: true,
    events: true,
    team: false,
    pricing: false,
    budgets: false,
  },
  permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'],
}

export function capsHasFeature(caps: Capabilities | null, feature: keyof CapabilitiesFeatures): boolean {
  return Boolean(caps?.initialized && caps.authenticated && !caps.must_change_password && caps.features[feature])
}

export function capsHasPermission(caps: Capabilities | null, permission: CapabilityPermission): boolean {
  return Boolean(caps?.initialized && caps.authenticated && !caps.must_change_password && caps.permissions.includes(permission))
}

export const isMemberActor = (caps: Capabilities | null): boolean => caps?.actor?.role === 'member'

export function readCapabilities(answer: unknown): Capabilities {
  if (!isObject(answer)) throw badAnswer()
  if (typeof answer.initialized !== 'boolean') throw badAnswer()
  if (answer.initialized === false) {
    if (answer.authenticated !== undefined && answer.authenticated !== false) throw badAnswer()
    if (answer.must_change_password !== undefined && answer.must_change_password !== false) throw badAnswer()
    if (answer.actor !== undefined && answer.actor !== null) throw badAnswer()
    if (answer.permissions !== undefined && (!Array.isArray(answer.permissions) || answer.permissions.length > 0)) throw badAnswer()
    return { initialized: false, authenticated: false, must_change_password: false, actor: null, features: { ...ZERO_FEATURES }, permissions: [] }
  }
  if (typeof answer.authenticated !== 'boolean' || typeof answer.must_change_password !== 'boolean') throw badAnswer()
  if (answer.actor !== null) {
    if (!isObject(answer.actor) || typeof answer.actor.id !== 'string' || typeof answer.actor.username !== 'string' || (answer.actor.role !== 'admin' && answer.actor.role !== 'member')) throw badAnswer()
  }
  if (!isObject(answer.features)) throw badAnswer()
  const allowPartialFeatures = !answer.authenticated || answer.must_change_password
  const features: CapabilitiesFeatures = { ...ZERO_FEATURES }
  for (const k of ['ledger', 'events', 'team', 'pricing', 'budgets'] as const) {
    const v = answer.features[k]
    if (v === undefined && allowPartialFeatures) {
      features[k] = false
    } else if (typeof v === 'boolean') {
      features[k] = v
    } else {
      throw badAnswer()
    }
  }
  if (!Array.isArray(answer.permissions) || answer.permissions.some((p) => typeof p !== 'string' || !CAPABILITY_PERMISSIONS.has(p))) throw badAnswer()
  return {
    initialized: true,
    authenticated: answer.authenticated,
    must_change_password: answer.must_change_password,
    actor: answer.actor as CapabilitiesActor | null,
    features,
    permissions: answer.permissions as CapabilityPermission[],
  }
}

export function readCallsStats(answer: CallsStatsView): CallsStatsView {
  const waits = answer.total?.waits
  if (!isObject(waits)) throw badAnswer()
  return answer
}

export function readAccountDetail(answer: AccountDetail): AccountDetailView {
  const file = answer.file
  if (file === null || file === undefined) return { ...answer, file: null }
  if (!isObject(file) || typeof file.adapter !== 'string') throw badAnswer()
  readFileSettings(file)
  return { ...answer, file }
}

type Kind = 'string' | 'number' | 'boolean' | 'array' | 'object' | 'nullable-string' | 'nullable-object' | 'nullable-array' | 'nullable-number' | 'nullable-boolean'
export type Spec = { [key: string]: Kind | Spec }

const kindOf = (v: unknown): string => (v === null ? 'null' : Array.isArray(v) ? 'array' : typeof v)

function matches(v: unknown, kind: Kind): boolean {
  if (kind === 'nullable-string') return v === null || typeof v === 'string'
  if (kind === 'nullable-object') return v === null || kindOf(v) === 'object'
  if (kind === 'nullable-array') return v === null || Array.isArray(v)
  if (kind === 'nullable-number') return v === null || typeof v === 'number'
  if (kind === 'nullable-boolean') return v === null || typeof v === 'boolean'
  return kindOf(v) === kind
}

const EVENT_SPEC: Spec = {
  id: 'string',
  kind: 'string',
  started_at: 'string',
  ended_at: 'nullable-string',
  accounts: 'array',
  models: 'array',
  account_spans: 'array',
  policies: 'array',
  projects: 'array',
  affected_calls: 'number',
  recovery: 'string',
  recovers_at: 'nullable-string',
}
const SPAN_SPEC: Spec = { account: 'string', channel: 'string', started_at: 'string', ended_at: 'nullable-string' }
const IMPACT_SPEC: Spec = { project: 'string', impact: 'string', code: 'nullable-string', policy: 'string', calls: 'number', filter: 'object' }
const TOTALS_SPEC: Spec = { absorbed: 'number', waited: 'number', unsaved: 'number', other: 'number', moved: 'number', still_waiting: 'number', affected_calls: 'number' }

function checkEvent(e: unknown): PoolEvent {
  const event = expectShape<PoolEvent>(e, EVENT_SPEC)
  for (const span of event.account_spans) expectShape<EventAccountSpan>(span, SPAN_SPEC)
  return event
}

const PRICE_SPEC: Spec = { input: 'number', output: 'number', cache_read: 'number', cache_write: 'number', cache_write_1h: 'number' }

function checkPrice(price: Price | null): void {
  if (price === null) return
  expectShape(price, { ...PRICE_SPEC, tiers: 'array' })
  for (const tier of price.tiers) expectShape(tier, { ...PRICE_SPEC, above: 'number' })
}

const OVERRIDE_SPEC: Spec = { account: 'nullable-string', upstream_model: 'nullable-string', price: 'nullable-object', price_rate: 'nullable-string', revision: 'number', updated_at: 'string', problem: 'nullable-string' }

function checkOverride(override: PriceOverride): void {
  expectShape(override, OVERRIDE_SPEC)
  if (override.price !== null) expectShape(override.price, { currency: 'string' })
  checkPrice(override.price)
}

export function readPricing(answer: Pricing): Pricing {
  for (const rate of answer.conversion_rates) expectShape(rate, { currency: 'string', rate: 'string', rate_source: 'string', rate_at: 'nullable-string' })
  for (const model of answer.models) {
    expectShape(model, { upstream_model: 'string', list_price: 'nullable-object', list_price_source: 'nullable-string', list_price_origin: 'nullable-string', accounts: 'array' })
    checkPrice(model.list_price)
    for (const account of model.accounts) {
      expectShape(account, { account: 'string', price: 'nullable-object', price_source: 'nullable-string', price_origin: 'nullable-string', discovered: 'boolean' })
      checkPrice(account.price)
    }
  }
  for (const override of answer.overrides ?? []) checkOverride(override)
  for (const rate of answer.account_rates) expectShape(rate, { account: 'string', price_rate: 'string', origin: 'string' })
  return answer
}

const RULE_SPEC: Spec = {
  id: 'string',
  origin: 'string',
  managed_by: 'string',
  project: 'nullable-string',
  model_pattern: 'nullable-string',
  matched_models: 'nullable-array',
  matched_model_count: 'nullable-number',
  metric: 'string',
  cap: 'number',
  cap_currency: 'nullable-string',
  cycle: 'string',
  cycle_hours: 'nullable-number',
  enforce: 'boolean',
  cycle_start: 'string',
  cycle_end: 'nullable-string',
  counted_since: 'string',
  used: 'number',
  reserved: 'number',
  estimated: 'number',
  cap_reached: 'boolean',
  problem: 'nullable-string',
}
const SINGLE_SPEC: Spec = { ...RULE_SPEC, key_id: 'nullable-string', target_missing: 'boolean', unpriced_attempts: 'number', would_reject_calls: 'number', backfilling: 'boolean' }
export const BUDGET_SPEC: Spec = { ...SINGLE_SPEC, user_id: 'nullable-string', username: 'nullable-string', uncovered_aliases: 'nullable-array', note: 'string' }
export const MY_BUDGET_SPEC: Spec = { ...SINGLE_SPEC, editable: 'boolean', note: 'nullable-string' }
const SHARED_BUDGET_SPEC: Spec = { ...RULE_SPEC, editable: 'boolean' }

export function readBudgets(answer: BudgetsAnswer): BudgetsAnswer {
  for (const rule of answer.rules) expectShape(rule, BUDGET_SPEC)
  for (const model of answer.unpriced_models) expectShape(model, { model: 'string', upstream_models: 'array' })
  return answer
}

export function readMyBudgets(answer: MyBudgetsAnswer): MyBudgetsAnswer {
  for (const rule of answer.own) expectShape(rule, MY_BUDGET_SPEC)
  for (const rule of answer.shared) expectShape(rule, SHARED_BUDGET_SPEC)
  return answer
}

const LIVE_COUNTS = ['queued', 'waiting', 'attempting', 'streaming', 'retrying'] as const
const PULSE_COUNTS = ['started', 'released', 'switched', 'ended', 'recovered', 'not_recovered'] as const
const numbers = (keys: readonly string[]): Spec => Object.fromEntries(keys.map((key) => [key, 'number' as const]))
const zeros = (keys: readonly string[]): Record<string, number> => Object.fromEntries(keys.map((key) => [key, 0]))
const LIVE_SPEC: Spec = {
  ...numbers(LIVE_COUNTS),
  snapshot_at: 'string',
  in_flight: 'number',
  pulse: numbers(PULSE_COUNTS),
  recent: { window_s: 'number', ended: 'number', recovered: 'number', not_recovered: 'number' },
  flows: 'array',
  omitted: { flows: 'number', calls: 'number' },
}

const filled = <T>(value: unknown, keys: readonly string[], spec: Spec): T => expectShape<T>({ ...zeros(keys), ...openObject(value) }, { ...numbers(keys), ...spec })

function readFrame<F>(answer: unknown, names: Spec): F {
  const frame = expectShape<{ flows: unknown[] }>(answer, LIVE_SPEC)
  const flows = frame.flows.map((flow) => {
    const { pulse = {}, ...counts } = filled<{ pulse?: unknown }>(flow, LIVE_COUNTS, names)
    return { ...counts, pulse: filled<LivePulse>(pulse, PULSE_COUNTS, {}) }
  })
  return { ...frame, flows } as F
}
export const readLiveFrame = (answer: unknown): LiveFrame => readFrame<LiveFrame>(answer, { project: 'nullable-string', model: 'nullable-string', account: 'nullable-string' })
export const readMyLiveFrame = (answer: unknown): MyLiveFrame => readFrame<MyLiveFrame>(answer, { project: 'nullable-string', model: 'nullable-string', key_id: 'string' })

export function readEvents(answer: EventsAnswer): EventsAnswer {
  for (const e of answer.events) checkEvent(e)
  return answer
}

export function readEventDetail(answer: EventDetail): EventDetail {
  checkEvent(answer.event)
  for (const g of answer.impacts) expectShape<EventImpactGroup>(g, IMPACT_SPEC)
  expectShape<EventTotals>(answer.totals, TOTALS_SPEC)
  return answer
}

export function expectShape<T>(value: unknown, spec: Spec): T {
  if (kindOf(value) !== 'object') throw badAnswer()
  const o = value as Record<string, unknown>
  for (const [key, want] of Object.entries(spec)) {
    const v = o[key]
    if (typeof want === 'string') {
      if (!matches(v, want)) throw badAnswer()
    } else expectShape(v, want)
  }
  return value as T
}

type Row = Record<string, unknown>
const WINDOW_KEYS = ['from', 'to', 'requested_from', 'period', 'clipped'] as const
const SEGMENT_KEYS = ['first_try', 'recovered', 'not_recovered', 'other', 'undetermined'] as const
const WAIT_KEYS = ['count', 'total_ms', 'median_ms', 'p95_ms', 'max_ms'] as const
const USAGE_KEYS = ['value', 'unit', 'source'] as const
const BUCKET_KEYS = ['from', 'to', 'calls', 'segments', 'cost_micros', 'list_cost_micros'] as const
const METRIC_KEYS = ['calls', 'segments', 'outcomes', 'codes', 'attempts', 'failed_attempts', 'blocked_failures', 'blocked_by_category', 'switches', 'switched_calls', 'queued_calls', 'waited_calls', 'call_hours', 'sessions', 'usage', 'cost_micros', 'list_cost_micros', 'failed_cost_micros', 'blocked_cost_micros', 'unpriced_calls', 'list_unpriced_calls', 'cost_missing_calls', 'waits', 'waits_partial', 'last_call_at'] as const
const ANSWER_KEYS = ['snapshot_at', 'currency', 'display_currency', 'display_rate', 'display_rate_source', 'display_rate_at', 'display_rate_stale', 'window', 'bucket_ms', 'total', 'groups', 'buckets'] as const

const asRow = (v: unknown): Row => {
  if (!isObject(v)) throw badAnswer()
  return v
}
function pick(src: unknown, keys: readonly string[], sub: Record<string, (v: unknown) => unknown> = {}): Row {
  const o = asRow(src)
  const out: Row = {}
  for (const k of keys) if (Object.hasOwn(o, k) && o[k] !== undefined) out[k] = sub[k] ? sub[k](o[k]) : o[k]
  return out
}
const dynamic = (each: (v: unknown) => unknown) => (v: unknown): Row => Object.fromEntries(Object.entries(asRow(v)).map(([k, x]) => [k, each(x)]))
const arrayOf = (each: (v: unknown) => unknown) => (v: unknown): unknown[] => {
  if (!Array.isArray(v)) throw badAnswer()
  return v.map(each)
}
const segments = (v: unknown) => pick(v, SEGMENT_KEYS)
const bucket = (v: unknown) => pick(v, BUCKET_KEYS, { segments })
const metrics = (v: unknown, extra: readonly string[] = [], sub: Record<string, (x: unknown) => unknown> = {}) =>
  pick(v, [...METRIC_KEYS, ...extra], { segments, outcomes: dynamic((x) => x), codes: dynamic((x) => x), blocked_by_category: dynamic((x) => x), usage: dynamic((x) => pick(x, USAGE_KEYS)), waits: dynamic((x) => pick(x, WAIT_KEYS)), ...sub })

export function rebuildStats(answer: unknown): Row {
  return pick(answer, ANSWER_KEYS, {
    window: (v) => pick(v, WINDOW_KEYS),
    total: (v) => metrics(v),
    groups: arrayOf((g) => metrics(g, ['key', 'buckets'], { buckets: arrayOf(bucket) })),
    buckets: arrayOf(bucket),
  })
}

export const STATS_KEY_TABLE = { window: WINDOW_KEYS, segments: SEGMENT_KEYS, wait: WAIT_KEYS, usage: USAGE_KEYS, bucket: BUCKET_KEYS, metrics: METRIC_KEYS, answer: ANSWER_KEYS } as const

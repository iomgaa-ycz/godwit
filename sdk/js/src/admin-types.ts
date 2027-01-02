import type { components, operations } from './generated/openapi.js'
import type { Operation, ROUTES } from './routes.js'

export type Schemas = components['schemas']
type Query<Name extends keyof operations> = NonNullable<operations[Name]['parameters']['query']>
type Fields<Request, Target extends keyof Request> = {
  [Name in keyof Omit<Request, Target>]?: Omit<Request, Target>[Name] | undefined
}

export type Answer<Name extends Operation> = Schemas[(typeof ROUTES)[Name]['answer']]

export type Account = Schemas['Account']
export type Accounts = Schemas['Accounts']
export type AccountDetail = Schemas['AccountDetail']
export type CallDetail = Schemas['CallDetail']
export type CallRow = Schemas['CallRow']
export type CallsAnswer = Schemas['CallsAnswer']
export type CallsStatsAnswer = Schemas['CallsStatsAnswer']
export type Capabilities = Schemas['Capabilities']
export type ClearCooldown = Schemas['ClearCooldown']
export type CodexLoginStarted = Schemas['CodexLoginStarted']
export type Config = Schemas['Config']
export type Counters = Schemas['Counters']
export type EventDetail = Schemas['EventDetail']
export type EventsAnswer = Schemas['EventsAnswer']
export type MyTokensAnswer = Schemas['MyTokensAnswer']
export type Plugins = Schemas['Plugins']
export type Presets = Schemas['Presets']
export type Pricing = Schemas['Pricing']
export type RefreshModels = Schemas['RefreshModels']
export type ResetBreaker = Schemas['ResetBreaker']
export type ReloadSource = Schemas['ReloadSource']
export type Status = Schemas['Status']

export type CallsFilters = Query<'calls'>
export type CallsStatsFilters = Query<'calls_stats'>
export type EventsFilters = Query<'events'>
export type CodexLogin = Omit<Schemas['CodexLoginRequest'], 'account'>

export type Reload = Schemas['Reload'] & {
  /** Every source was applied and no watch error was reported. */
  readonly ok: boolean
  /** The sources that were skipped, such as empty files. */
  readonly skipped: readonly ReloadSource[]
}
export type AccountWrite = Omit<Schemas['WriteResult'], 'reload'> & { reload: Reload }
export type Restore = Schemas['Restore'] & {
  /** True only for the result "restored". */
  readonly restored: boolean
}
export type RevokeMyTokenResult = Schemas['RevokeMyTokenResult'] & {
  /** True only for the result "revoked". */
  readonly revoked: boolean
}
export type CodexLoginStatus = Schemas['CodexLoginStatus'] & {
  /** The login is over. True for every status other than "pending" and "writing", also for unknown ones. */
  readonly terminal: boolean
}

export type Budget = Schemas['Budget']
export type BudgetsAnswer = Schemas['BudgetsAnswer']
export type TokenWeights = Schemas['TokenWeights']
export type SourceAccess = Schemas['SourceAccess']
export type ModelAccess = Schemas['ModelAccess']
export type TeamUser = Schemas['TeamUser']
export type TeamUsers = Schemas['TeamUsers']
export type TeamGroup = Schemas['TeamGroup']
export type TeamGroups = Schemas['TeamGroups']
export type TeamProject = Schemas['TeamProject']
export type TeamProjects = Schemas['TeamProjects']
export type TeamKey = Schemas['TeamKey']
export type TeamKeys = Schemas['TeamKeys']
export type DeleteGroupResult = Schemas['DeleteGroupResult']
export type DeleteProjectResult = Schemas['DeleteProjectResult']
export type GrantMemberResult = Schemas['GrantMemberResult']
export type RevokeMemberResult = Schemas['RevokeMemberResult']
export type DisableKeyResult = Schemas['DisableKeyResult']

export type TeamKeysFilters = Query<'team_keys'>
export type UserAccessChanges = Fields<Schemas['UserAccessRequest'], 'id'>
export type GroupSettings = Fields<Schemas['CreateGroupRequest'], 'name'>
export type GroupChanges = Fields<Schemas['UpdateGroupRequest'], 'name'>
export type ProjectSettings = Fields<Schemas['ProjectSettingsRequest'], 'name'>
export type ProjectChanges = Fields<Schemas['UpdateProjectRequest'], 'name'>

export type MyBudgetsAnswer = Schemas['MyBudgetsAnswer']
export type MyOwnBudget = Schemas['MyOwnBudget']
export type MySharedBudget = Schemas['MySharedBudget']
export type MySourcesAnswer = Schemas['MySourcesAnswer']
export type MyProject = Schemas['MyProject']
export type MyProjectsAnswer = Schemas['MyProjectsAnswer']
export type MyCallDetail = Schemas['MyCallDetail']
export type MyCallRow = Schemas['MyCallRow']
export type MyCallsAnswer = Schemas['MyCallsAnswer']
export type MyCallsStatsAnswer = Schemas['MyCallsStatsAnswer']
export type MyKey = Schemas['MyKey']
export type MyKeysAnswer = Schemas['MyKeysAnswer']

export type MyCallsFilters = Query<'my_calls'>
export type MyCallsStatsFilters = Query<'my_calls_stats'>
export type MyKeysFilters = Query<'my_keys'>

export interface RequestOptions {
  /** Aborts the request, the wait before a retry or the wait between two status queries. */
  signal?: AbortSignal | undefined
}

export interface AdminRequest extends RequestOptions {
  target?: string
  filters?: object
  body?: object
}

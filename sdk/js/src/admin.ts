import type {
  AccountDetail,
  Accounts,
  AccountWrite,
  AdminRequest,
  Answer,
  BudgetsAnswer,
  CallDetail,
  CallsAnswer,
  CallsFilters,
  CallsStatsAnswer,
  CallsStatsFilters,
  Capabilities,
  ClearCooldown,
  CodexLogin,
  CodexLoginStarted,
  CodexLoginStatus,
  Config,
  Counters,
  DeleteGroupResult,
  DeleteProjectResult,
  DisableKeyResult,
  EventDetail,
  EventsAnswer,
  EventsFilters,
  GrantMemberResult,
  GroupChanges,
  GroupSettings,
  MyBudgetsAnswer,
  MyCallDetail,
  MyCallsAnswer,
  MyCallsFilters,
  MyCallsStatsAnswer,
  MyCallsStatsFilters,
  MyKey,
  MyKeysAnswer,
  MyKeysFilters,
  MyProject,
  MyProjectsAnswer,
  MySourcesAnswer,
  MyTokensAnswer,
  Plugins,
  Presets,
  Pricing,
  ProjectChanges,
  ProjectSettings,
  RefreshModels,
  Reload,
  RequestOptions,
  ResetBreaker,
  Restore,
  RevokeMemberResult,
  RevokeMyTokenResult,
  Schemas,
  Status,
  TeamGroup,
  TeamGroups,
  TeamKey,
  TeamKeys,
  TeamKeysFilters,
  TeamProject,
  TeamProjects,
  TeamUser,
  TeamUsers,
  UserAccessChanges,
} from './admin-types.js'
import type { Operation } from './routes.js'
import { isObject } from './shape.js'

export type SendAdmin = <Name extends Operation>(operation: Name, request: AdminRequest) => Promise<Answer<Name>>
export type Sleep = (seconds: number, signal: AbortSignal | undefined) => Promise<void>

function derive<T extends object, D extends object>(answer: T, derived: D): T & D {
  for (const [name, value] of Object.entries(derived)) {
    Object.defineProperty(answer, name, { value, enumerable: false })
  }
  return answer as T & D
}

function reloadAnswer(answer: Schemas['Reload']): Reload {
  return derive(answer, {
    ok: answer.watch_errors.length === 0 && answer.results.every((source) => source.result === 'applied'),
    skipped: answer.results.filter((source) => source.result === 'skipped'),
  })
}

function loginAnswer(answer: Schemas['CodexLoginStatus']): CodexLoginStatus {
  return derive(answer, { terminal: answer.status !== 'pending' && answer.status !== 'writing' })
}

function naming<T extends Record<string, string>>(target: T): T {
  for (const [name, value] of Object.entries(target)) {
    if (typeof value !== 'string' || !value) throw new TypeError(`${name} must be a nonempty string`)
  }
  return target
}

function settingsBody(target: { id: string } | { name: string }, settings: object): object {
  if (!isObject(settings)) throw new TypeError('the settings must be an object')
  for (const name of Object.keys(naming(target))) {
    if (name in settings) throw new TypeError(`the settings must not contain ${name}`)
  }
  return { ...target, ...settings }
}

function changesBody(target: { id: string } | { name: string }, changes: object): object {
  const body = settingsBody(target, changes)
  if (Object.values(changes).every((value) => value === undefined)) throw new TypeError('there is nothing to change')
  return body
}

/**
 * The management API. Every method resolves to the parsed answer of the gateway
 * with its original field names. HTTP 200 does not mean that a restore or a
 * reload worked: check `restored`, `ok` and `skipped`.
 *
 * Reads are resent when no complete answer arrives; writes are never resent.
 */
export class Admin {
  readonly #send: SendAdmin
  readonly #sleep: Sleep

  constructor(send: SendAdmin, sleep: Sleep) {
    this.#send = send
    this.#sleep = sleep
  }

  async accounts(options: RequestOptions = {}): Promise<Accounts> {
    return this.#send('accounts', { signal: options.signal })
  }

  async account(id: string, options: RequestOptions = {}): Promise<AccountDetail> {
    return this.#send('account', { target: id, signal: options.signal })
  }

  /** Adds an account file. A preset only fills in the adapter and the initial settings. */
  async createAccount(
    account: string,
    definition: Schemas['CreateAccountRequest']['definition'],
    options: RequestOptions & { preset?: string | undefined } = {},
  ): Promise<AccountWrite> {
    const { preset, signal } = options
    return this.#write('create_account', { account, definition, preset }, signal)
  }

  /** Merges a patch into an account file: objects merge, arrays are replaced and null deletes. */
  async updateAccount(
    account: string,
    patch: Schemas['UpdateAccountRequest']['patch'],
    options: RequestOptions = {},
  ): Promise<AccountWrite> {
    return this.#write('update_account', { account, patch }, options.signal)
  }

  async deleteAccount(account: string, options: RequestOptions = {}): Promise<AccountWrite> {
    return this.#write('delete_account', { account }, options.signal)
  }

  async clearCooldown(account: string, options: RequestOptions = {}): Promise<ClearCooldown> {
    return this.#send('clear_cooldown', { body: { account }, signal: options.signal })
  }

  /**
   * Lets the next call given to an account try it when its breaker is open; the breaker closes only after that call
   * succeeds. `reset` is false when the breaker was not open.
   */
  async resetBreaker(account: string, options: RequestOptions = {}): Promise<ResetBreaker> {
    return this.#send('reset_breaker', { body: { account }, signal: options.signal })
  }

  /** Spends an upstream quota reset. After "uncertain", check the account before trying again. */
  async restore(account: string, options: RequestOptions = {}): Promise<Restore> {
    const restore = await this.#send('restore', { body: { account }, signal: options.signal })
    return derive(restore, { restored: restore.result === 'restored' })
  }

  async refreshModels(account: string, options: RequestOptions = {}): Promise<RefreshModels> {
    return this.#send('refresh_models', { body: { account }, signal: options.signal })
  }

  async presets(options: RequestOptions = {}): Promise<Presets> {
    return this.#send('presets', { signal: options.signal })
  }

  /** One page of calls. The list keeps changing, so pages fetched one after another may overlap. */
  async calls(filters: CallsFilters = {}, options: RequestOptions = {}): Promise<CallsAnswer> {
    return this.#send('calls', { filters, signal: options.signal })
  }

  async callsStats(filters: CallsStatsFilters = {}, options: RequestOptions = {}): Promise<CallsStatsAnswer> {
    return this.#send('calls_stats', { filters, signal: options.signal })
  }

  /** One call by its id, or by `id@process_start`. */
  async call(id: string, options: RequestOptions = {}): Promise<CallDetail> {
    return this.#send('call_detail', { target: id, signal: options.signal })
  }

  async events(filters: EventsFilters = {}, options: RequestOptions = {}): Promise<EventsAnswer> {
    return this.#send('events', { filters, signal: options.signal })
  }

  async event(id: string, options: RequestOptions = {}): Promise<EventDetail> {
    return this.#send('event_detail', { target: id, signal: options.signal })
  }

  async counters(options: RequestOptions = {}): Promise<Counters> {
    return this.#send('counters', { signal: options.signal })
  }

  async status(options: RequestOptions = {}): Promise<Status> {
    return this.#send('status', { signal: options.signal })
  }

  async config(options: RequestOptions = {}): Promise<Config> {
    return this.#send('config', { signal: options.signal })
  }

  async plugins(options: RequestOptions = {}): Promise<Plugins> {
    return this.#send('plugins', { signal: options.signal })
  }

  async pricing(options: RequestOptions = {}): Promise<Pricing> {
    return this.#send('pricing', { signal: options.signal })
  }

  /** Every team budget with its use in the running cycle. The token weights are decimal strings. */
  async budgets(options: RequestOptions = {}): Promise<BudgetsAnswer> {
    return this.#send('budgets', { signal: options.signal })
  }

  /** What the token may do. Before the first administrator exists the answer is only `{ initialized: false }`. */
  async capabilities(options: RequestOptions = {}): Promise<Capabilities> {
    return this.#send('capabilities', { signal: options.signal })
  }

  async myTokens(options: RequestOptions = {}): Promise<MyTokensAnswer> {
    return this.#send('my_tokens', { signal: options.signal })
  }

  async revokeMyToken(id: string, options: RequestOptions = {}): Promise<RevokeMyTokenResult> {
    const revocation = await this.#send('revoke_my_token', { body: naming({ id }), signal: options.signal })
    return derive(revocation, { revoked: revocation.result === 'revoked' })
  }

  async reload(options: RequestOptions = {}): Promise<Reload> {
    return reloadAnswer(await this.#send('reload', { signal: options.signal }))
  }

  /** Starts a Codex device login; the person finishes it in a browser with the returned code. */
  async codexLoginStart(
    account: string,
    login: CodexLogin = {},
    options: RequestOptions = {},
  ): Promise<CodexLoginStarted> {
    const body = { ...login, account }
    return this.#send('codex_login_start', { body, signal: options.signal })
  }

  /** Logs an existing account in again and replaces only its credential. */
  async codexLoginRelogin(account: string, options: RequestOptions = {}): Promise<CodexLoginStarted> {
    return this.#send('codex_login_relogin', { body: { account }, signal: options.signal })
  }

  async codexLoginStatus(session: string, options: RequestOptions = {}): Promise<CodexLoginStatus> {
    return this.#login('codex_login_status', session, options.signal)
  }

  async codexLoginCancel(session: string, options: RequestOptions = {}): Promise<CodexLoginStatus> {
    return this.#login('codex_login_cancel', session, options.signal)
  }

  /** Queries the login status until it is terminal. A failed query ends the wait with its error. */
  async codexLoginWait(
    session: string,
    options: RequestOptions & { intervalSeconds?: number | undefined } = {},
  ): Promise<CodexLoginStatus> {
    const { intervalSeconds = 5, signal } = options
    if (!Number.isFinite(intervalSeconds) || intervalSeconds <= 0) {
      throw new TypeError('intervalSeconds must be a positive finite number')
    }
    for (;;) {
      const status = await this.codexLoginStatus(session, { signal })
      if (status.terminal) return status
      await this.#sleep(intervalSeconds, signal)
      signal?.throwIfAborted()
    }
  }

  async teamUsers(options: RequestOptions = {}): Promise<TeamUsers> {
    return this.#send('team_users', { signal: options.signal })
  }

  async teamUser(id: string, options: RequestOptions = {}): Promise<TeamUser> {
    return this.#send('team_user', { target: id, signal: options.signal })
  }

  /** Disables a user and revokes all management tokens and keys of the user for good. */
  async disableUser(id: string, options: RequestOptions = {}): Promise<TeamUser> {
    return this.#send('disable_user', { body: naming({ id }), signal: options.signal })
  }

  /** Changes what a user may use besides the groups. A field left out stays as it is; null removes it. */
  async changeUserAccess(id: string, changes: UserAccessChanges, options: RequestOptions = {}): Promise<TeamUser> {
    return this.#send('change_user_access', { body: changesBody({ id }, changes), signal: options.signal })
  }

  async teamGroups(options: RequestOptions = {}): Promise<TeamGroups> {
    return this.#send('team_groups', { signal: options.signal })
  }

  async teamGroup(name: string, options: RequestOptions = {}): Promise<TeamGroup> {
    return this.#send('team_group', { target: name, signal: options.signal })
  }

  async createGroup(name: string, settings: GroupSettings = {}, options: RequestOptions = {}): Promise<TeamGroup> {
    return this.#send('create_group', { body: settingsBody({ name }, settings), signal: options.signal })
  }

  /** A field left out stays as it is; a list replaces the whole list. */
  async updateGroup(name: string, changes: GroupChanges, options: RequestOptions = {}): Promise<TeamGroup> {
    return this.#send('update_group', { body: changesBody({ name }, changes), signal: options.signal })
  }

  async deleteGroup(name: string, options: RequestOptions = {}): Promise<DeleteGroupResult> {
    return this.#send('delete_group', { body: naming({ name }), signal: options.signal })
  }

  async teamProjects(options: RequestOptions = {}): Promise<TeamProjects> {
    return this.#send('team_projects', { signal: options.signal })
  }

  async teamProject(name: string, options: RequestOptions = {}): Promise<TeamProject> {
    return this.#send('team_project', { target: name, signal: options.signal })
  }

  async createProject(
    name: string,
    settings: ProjectSettings = {},
    options: RequestOptions = {},
  ): Promise<TeamProject> {
    return this.#send('create_project', { body: settingsBody({ name }, settings), signal: options.signal })
  }

  /** A setting left out stays as it is; null removes it. */
  async updateProject(name: string, changes: ProjectChanges, options: RequestOptions = {}): Promise<TeamProject> {
    return this.#send('update_project', { body: changesBody({ name }, changes), signal: options.signal })
  }

  async deleteProject(name: string, options: RequestOptions = {}): Promise<DeleteProjectResult> {
    return this.#send('delete_project', { body: naming({ name }), signal: options.signal })
  }

  async grantProjectMember(userId: string, project: string, options: RequestOptions = {}): Promise<GrantMemberResult> {
    return this.#send('grant_project_member', { body: naming({ user_id: userId, project }), signal: options.signal })
  }

  async revokeProjectMember(
    userId: string,
    project: string,
    options: RequestOptions = {},
  ): Promise<RevokeMemberResult> {
    return this.#send('revoke_project_member', { body: naming({ user_id: userId, project }), signal: options.signal })
  }

  /** The stored keys of every user, or of one `owner`, a user id. */
  async teamKeys(filters: TeamKeysFilters = {}, options: RequestOptions = {}): Promise<TeamKeys> {
    return this.#send('team_keys', { filters, signal: options.signal })
  }

  async teamKey(id: string, options: RequestOptions = {}): Promise<TeamKey> {
    return this.#send('team_key', { target: id, signal: options.signal })
  }

  /** Disables a key and its child keys for good. */
  async disableKey(id: string, options: RequestOptions = {}): Promise<DisableKeyResult> {
    return this.#send('disable_key', { body: naming({ id }), signal: options.signal })
  }

  /** `own` holds the budgets of the user and the keys of the user; the amounts in `shared` are totals over everybody. */
  async myBudgets(options: RequestOptions = {}): Promise<MyBudgetsAnswer> {
    return this.#send('my_budgets', { signal: options.signal })
  }

  /** The shared accounts the current user may use. */
  async mySources(options: RequestOptions = {}): Promise<MySourcesAnswer> {
    return this.#send('my_sources', { signal: options.signal })
  }

  /** The projects the current user is a member of and the personal project. */
  async myProjects(options: RequestOptions = {}): Promise<MyProjectsAnswer> {
    return this.#send('my_projects', { signal: options.signal })
  }

  async myProject(name: string, options: RequestOptions = {}): Promise<MyProject> {
    return this.#send('my_project', { target: name, signal: options.signal })
  }

  /** One page of the calls made with keys of the current user. */
  async myCalls(filters: MyCallsFilters = {}, options: RequestOptions = {}): Promise<MyCallsAnswer> {
    return this.#send('my_calls', { filters, signal: options.signal })
  }

  async myCallsStats(filters: MyCallsStatsFilters = {}, options: RequestOptions = {}): Promise<MyCallsStatsAnswer> {
    return this.#send('my_calls_stats', { filters, signal: options.signal })
  }

  async myCall(id: string, options: RequestOptions = {}): Promise<MyCallDetail> {
    return this.#send('my_call', { target: id, signal: options.signal })
  }

  async myKeys(filters: MyKeysFilters = {}, options: RequestOptions = {}): Promise<MyKeysAnswer> {
    return this.#send('my_keys', { filters, signal: options.signal })
  }

  async myKey(id: string, options: RequestOptions = {}): Promise<MyKey> {
    return this.#send('my_key', { target: id, signal: options.signal })
  }

  /** Disables a key of the current user and its child keys for good. */
  async disableMyKey(id: string, options: RequestOptions = {}): Promise<DisableKeyResult> {
    return this.#send('disable_my_key', { body: naming({ id }), signal: options.signal })
  }

  async #write(
    operation: 'create_account' | 'update_account' | 'delete_account',
    body: object,
    signal: AbortSignal | undefined,
  ): Promise<AccountWrite> {
    const answer = await this.#send(operation, { body, signal })
    return { ...answer, reload: reloadAnswer(answer.reload) }
  }

  async #login(
    operation: 'codex_login_status' | 'codex_login_cancel',
    session: string,
    signal: AbortSignal | undefined,
  ): Promise<CodexLoginStatus> {
    return loginAnswer(await this.#send(operation, { body: { session }, signal }))
  }
}

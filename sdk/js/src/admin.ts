import type { components, operations } from './generated/openapi.js'
import type { Operation } from './routes.js'

type Schemas = components['schemas']
type Query<Name extends keyof operations> = NonNullable<operations[Name]['parameters']['query']>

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
export type RefreshModels = Schemas['RefreshModels']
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

export interface RequestOptions {
  /** Aborts the request, the wait before a retry or the wait between two status queries. */
  signal?: AbortSignal | undefined
}

export interface AdminRequest extends RequestOptions {
  id?: string
  filters?: object
  body?: object
}

export type SendAdmin = (operation: Operation, request: AdminRequest) => Promise<unknown>
export type Sleep = (seconds: number, signal: AbortSignal | undefined) => Promise<void>

// The derived properties are not enumerable: serializing or comparing an answer sees what the gateway sent.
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

  /** @internal */
  constructor(send: SendAdmin, sleep: Sleep) {
    this.#send = send
    this.#sleep = sleep
  }

  async accounts(options: RequestOptions = {}): Promise<Accounts> {
    return (await this.#send('accounts', { signal: options.signal })) as Accounts
  }

  async account(id: string, options: RequestOptions = {}): Promise<AccountDetail> {
    return (await this.#send('account', { id, signal: options.signal })) as AccountDetail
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
    return (await this.#send('clear_cooldown', { body: { account }, signal: options.signal })) as ClearCooldown
  }

  /** Spends an upstream quota reset. After "uncertain", check the account before trying again. */
  async restore(account: string, options: RequestOptions = {}): Promise<Restore> {
    const answer = await this.#send('restore', { body: { account }, signal: options.signal })
    const restore = answer as Schemas['Restore']
    return derive(restore, { restored: restore.result === 'restored' })
  }

  async refreshModels(account: string, options: RequestOptions = {}): Promise<RefreshModels> {
    return (await this.#send('refresh_models', { body: { account }, signal: options.signal })) as RefreshModels
  }

  async presets(options: RequestOptions = {}): Promise<Presets> {
    return (await this.#send('presets', { signal: options.signal })) as Presets
  }

  /** One page of calls. The list keeps changing, so pages fetched one after another may overlap. */
  async calls(filters: CallsFilters = {}, options: RequestOptions = {}): Promise<CallsAnswer> {
    return (await this.#send('calls', { filters, signal: options.signal })) as CallsAnswer
  }

  async callsStats(filters: CallsStatsFilters = {}, options: RequestOptions = {}): Promise<CallsStatsAnswer> {
    return (await this.#send('calls_stats', { filters, signal: options.signal })) as CallsStatsAnswer
  }

  /** One call by its id, or by `id@process_start`. */
  async call(id: string, options: RequestOptions = {}): Promise<CallDetail> {
    return (await this.#send('call_detail', { id, signal: options.signal })) as CallDetail
  }

  async events(filters: EventsFilters = {}, options: RequestOptions = {}): Promise<EventsAnswer> {
    return (await this.#send('events', { filters, signal: options.signal })) as EventsAnswer
  }

  async event(id: string, options: RequestOptions = {}): Promise<EventDetail> {
    return (await this.#send('event_detail', { id, signal: options.signal })) as EventDetail
  }

  async counters(options: RequestOptions = {}): Promise<Counters> {
    return (await this.#send('counters', { signal: options.signal })) as Counters
  }

  async status(options: RequestOptions = {}): Promise<Status> {
    return (await this.#send('status', { signal: options.signal })) as Status
  }

  async config(options: RequestOptions = {}): Promise<Config> {
    return (await this.#send('config', { signal: options.signal })) as Config
  }

  async plugins(options: RequestOptions = {}): Promise<Plugins> {
    return (await this.#send('plugins', { signal: options.signal })) as Plugins
  }

  /** What the token may do. Before the first administrator exists the answer is only `{ initialized: false }`. */
  async capabilities(options: RequestOptions = {}): Promise<Capabilities> {
    return (await this.#send('capabilities', { signal: options.signal })) as Capabilities
  }

  async myTokens(options: RequestOptions = {}): Promise<MyTokensAnswer> {
    return (await this.#send('my_tokens', { signal: options.signal })) as MyTokensAnswer
  }

  async revokeMyToken(id: string, options: RequestOptions = {}): Promise<RevokeMyTokenResult> {
    if (typeof id !== 'string' || !id) throw new TypeError('the token id must be a nonempty string')
    const answer = await this.#send('revoke_my_token', { body: { id }, signal: options.signal })
    const revocation = answer as Schemas['RevokeMyTokenResult']
    return derive(revocation, { revoked: revocation.result === 'revoked' })
  }

  async reload(options: RequestOptions = {}): Promise<Reload> {
    return reloadAnswer((await this.#send('reload', { signal: options.signal })) as Schemas['Reload'])
  }

  /** Starts a Codex device login; the person finishes it in a browser with the returned code. */
  async codexLoginStart(
    account: string,
    login: CodexLogin = {},
    options: RequestOptions = {},
  ): Promise<CodexLoginStarted> {
    const body = { ...login, account }
    return (await this.#send('codex_login_start', { body, signal: options.signal })) as CodexLoginStarted
  }

  /** Logs an existing account in again and replaces only its credential. */
  async codexLoginRelogin(account: string, options: RequestOptions = {}): Promise<CodexLoginStarted> {
    return (await this.#send('codex_login_relogin', { body: { account }, signal: options.signal })) as CodexLoginStarted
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

  async #write(operation: Operation, body: object, signal: AbortSignal | undefined): Promise<AccountWrite> {
    const answer = (await this.#send(operation, { body, signal })) as Schemas['WriteResult']
    return { ...answer, reload: reloadAnswer(answer.reload) }
  }

  async #login(
    operation: Operation,
    session: string,
    signal: AbortSignal | undefined,
  ): Promise<CodexLoginStatus> {
    return loginAnswer((await this.#send(operation, { body: { session }, signal })) as Schemas['CodexLoginStatus'])
  }
}

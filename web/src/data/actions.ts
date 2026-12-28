// The writes the pages run. Each one goes to the loaded backend, so the same
// call works against the development fake gateway and the management API.
// What a write marks stale is decided by `useWrite` (data/hooks.ts), not here.

import type { ReadOptions, StatsQuery } from './api'
import type { BootstrapBody, ChangePasswordBody, CodexStartBody, CreateAccountBody, CreateMyTokenBody, SignInBody, UpdateAccountBody } from './contract'
import { loadBackend, type Backend } from './backend'
import { failureCode } from './errors'
import { activeHold } from './poll'
import { confirmLogin, currentEpoch, enterBootstrap, finishBootstrap, sessionSnapshot, superseded, trackPasswordChange } from './session'

export const clearCooldown = (account: string) => loadBackend().then((b) => b.clearCooldown({ account }))
export const restoreQuota = (account: string) => loadBackend().then((b) => b.restore({ account }))
export const refreshModels = (account: string) => loadBackend().then((b) => b.refreshModels({ account }))
export const reloadConfig = () => loadBackend().then((b) => b.reload())
export const createAccount = (body: CreateAccountBody) => loadBackend().then((b) => b.createAccount(body))
export const updateAccount = (body: UpdateAccountBody) => loadBackend().then((b) => b.updateAccount(body))
export const deleteAccount = (account: string) => loadBackend().then((b) => b.deleteAccount({ account }))
export const startCodexLogin = (body: CodexStartBody) => loadBackend().then((b) => b.startCodexLogin(body))
export const startCodexRelogin = (account: string) => loadBackend().then((b) => b.startCodexRelogin({ account }))
export const cancelCodexLogin = (session: string) => loadBackend().then((b) => b.cancelCodexLogin({ session }))

export const createMyToken = (body: CreateMyTokenBody) => loadBackend().then((b) => b.createMyToken(body))
export const revokeMyToken = (id: string) => loadBackend().then((b) => b.revokeMyToken({ id }))

/**
 * Sign in, then ask the gateway whether the session took and what it may do:
 * `change_password` is a session that has to set a password of its own before
 * anything else. A gateway without an administrator goes to the set-up page
 * instead. A check a sign-out overtook ends as a superseded answer: no result,
 * no notice.
 */
export async function signIn(body: SignInBody): Promise<'ok' | 'change_password'> {
  try {
    await (await loadBackend()).signIn(body)
  } catch (error) {
    if (failureCode(error) !== 'admin_uninitialized') throw error
    enterBootstrap()
    throw superseded()
  }
  const answer = await confirmLogin()
  if (answer.kind === 'failed') throw { code: answer.code }
  if (answer.kind === 'stale') throw superseded()
  return sessionSnapshot().capabilities?.must_change_password ? 'change_password' : 'ok'
}

/** Create the first administrator. A gateway someone else already set up has nothing left to do here: both ends lead to the sign-in page, each with its own notice. */
export async function bootstrap(body: BootstrapBody): Promise<void> {
  try {
    await (await loadBackend()).bootstrap(body)
  } catch (error) {
    if (failureCode(error) !== 'already_initialized') throw error
    finishBootstrap('already_initialized')
    throw superseded()
  }
  finishBootstrap('initialized')
}

/** Set a new password. The gateway then ends every session of the user, this one included. */
export const changeMyPassword = (body: ChangePasswordBody): Promise<void> => trackPasswordChange(async () => (await loadBackend()).changeMyPassword(body))

/** A read made outside a query. A ban in force sends nothing, like every other read. */
async function oneShot<T>(read: (backend: Backend) => Promise<T>, epoch?: number): Promise<T> {
  if (epoch !== undefined && currentEpoch() !== epoch) throw superseded()
  const hold = activeHold()
  if (hold) throw { code: hold.code, status: 403, held: true }
  return read(await loadBackend())
}

/** The login's status, read once: a read in every respect but its verb, so a ban in force sends nothing and the caller can abort it. */
export const codexLoginStatus = (session: string, opts?: ReadOptions) => oneShot((b) => b.codexLoginStatus({ session }, opts))

/** The account's file, read once. With `epoch` it is sent only into the session it was asked in: a sign-out or an ended session since then makes it a superseded answer and nothing goes out. */
export const readAccount = (id: string, opts?: ReadOptions & { epoch?: number }) => oneShot((b) => b.account(id, opts?.signal ? { signal: opts.signal } : undefined), opts?.epoch)

export const accountExists = (id: string, opts?: ReadOptions & { epoch?: number }) =>
  readAccount(id, opts)
    .then(() => true)
    .catch((e: unknown) => {
      if ((e as { code?: string }).code === 'account_not_found') return false
      throw e
    })

/** One call's record, read once. The reference is `<id>` or `<id>@<process_start>`; a ban in force sends nothing. */
export const readCall = (ref: string, opts?: ReadOptions) => oneShot((b) => b.call(ref, opts?.signal ? { signal: opts.signal } : undefined))

/** The reads of a project export: each goes out when the export asks for it, never from a cache, and a ban in force sends nothing. */
export const exportReaders = {
  stats: (query: StatsQuery, signal: AbortSignal) => oneShot((b) => b.callsStats(query, { signal })),
  status: (signal: AbortSignal) => oneShot((b) => b.status({ signal })),
}

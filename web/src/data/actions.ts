import type { ReadOptions, StatsQuery } from './api'
import type {
  BootstrapBody,
  ChangeKeyAccessBody,
  ChangePasswordBody,
  ChangeUserRoleBody,
  CodexStartBody,
  CreateAccountBody,
  CreateBudgetBody,
  CreateGroupBody,
  CreateKeyBody,
  CreateMyBudgetBody,
  CreateMyKeyBody,
  CreateMyTokenBody,
  CreateProjectBody,
  CreateUserBody,
  DeletePriceOverrideBody,
  DeriveKeyBody,
  DeriveMyKeyBody,
  EnableUserBody,
  NarrowMyKeyBody,
  ProjectMemberBody,
  ResetUserPasswordBody,
  SetPriceOverrideBody,
  SignInBody,
  UpdateAccountBody,
  UpdateBudgetBody,
  UpdateGroupBody,
  UpdateMyBudgetBody,
  UpdateProjectBody,
  UserAccessBody,
} from './contract'
import { loadBackend, type Backend } from './backend'
import { failureCode } from './errors'
import { activeHold } from './poll'
import { confirmLogin, currentEpoch, enterBootstrap, finishBootstrap, sessionSnapshot, superseded, trackPasswordChange } from './session'

export const clearCooldown = (account: string) => loadBackend().then((b) => b.clearCooldown({ account }))
export const resetBreaker = (account: string) => loadBackend().then((b) => b.resetBreaker({ account }))
export const restoreQuota = (account: string) => loadBackend().then((b) => b.restore({ account }))
export const refreshModels = (account: string) => loadBackend().then((b) => b.refreshModels({ account }))
export const reloadConfig = () => loadBackend().then((b) => b.reload())
export const createAccount = (body: CreateAccountBody) => loadBackend().then((b) => b.createAccount(body))
export const updateAccount = (body: UpdateAccountBody) => loadBackend().then((b) => b.updateAccount(body))
export const deleteAccount = (account: string) => loadBackend().then((b) => b.deleteAccount({ account }))
export const startCodexLogin = (body: CodexStartBody) => loadBackend().then((b) => b.startCodexLogin(body))
export const startCodexRelogin = (account: string) => loadBackend().then((b) => b.startCodexRelogin({ account }))
export const cancelCodexLogin = (session: string) => loadBackend().then((b) => b.cancelCodexLogin({ session }))

export const setPriceOverride = (body: SetPriceOverrideBody) => loadBackend().then((b) => b.setPriceOverride(body))
export const deletePriceOverride = (body: DeletePriceOverrideBody) => loadBackend().then((b) => b.deletePriceOverride(body))

export const createMyToken = (body: CreateMyTokenBody) => loadBackend().then((b) => b.createMyToken(body))
export const revokeMyToken = (id: string) => loadBackend().then((b) => b.revokeMyToken({ id }))

export const createUser = (body: CreateUserBody) => loadBackend().then((b) => b.createUser(body))
export const changeUserRole = (body: ChangeUserRoleBody) => loadBackend().then((b) => b.changeUserRole(body))
export const resetUserPassword = (body: ResetUserPasswordBody) => loadBackend().then((b) => b.resetUserPassword(body))
export const enableUser = (body: EnableUserBody) => loadBackend().then((b) => b.enableUser(body))
export const disableUser = (id: string) => loadBackend().then((b) => b.disableUser({ id }))
export const changeUserAccess = (body: UserAccessBody) => loadBackend().then((b) => b.changeUserAccess(body))
export const createGroup = (body: CreateGroupBody) => loadBackend().then((b) => b.createGroup(body))
export const updateGroup = (body: UpdateGroupBody) => loadBackend().then((b) => b.updateGroup(body))
export const deleteGroup = (name: string) => loadBackend().then((b) => b.deleteGroup({ name }))
export const createProject = (body: CreateProjectBody) => loadBackend().then((b) => b.createProject(body))
export const updateProject = (body: UpdateProjectBody) => loadBackend().then((b) => b.updateProject(body))
export const deleteProject = (name: string) => loadBackend().then((b) => b.deleteProject({ name }))
export const grantProjectMember = (body: ProjectMemberBody) => loadBackend().then((b) => b.grantProjectMember(body))
export const revokeProjectMember = (body: ProjectMemberBody) => loadBackend().then((b) => b.revokeProjectMember(body))
export const createKey = (body: CreateKeyBody) => loadBackend().then((b) => b.createKey(body))
export const deriveKey = (body: DeriveKeyBody) => loadBackend().then((b) => b.deriveKey(body))
export const rotateKey = (id: string) => loadBackend().then((b) => b.rotateKey({ id }))
export const changeKeyAccess = (body: ChangeKeyAccessBody) => loadBackend().then((b) => b.changeKeyAccess(body))
export const disableKey = (id: string) => loadBackend().then((b) => b.disableKey({ id }))

export const createMyKey = (body: CreateMyKeyBody) => loadBackend().then((b) => b.createMyKey(body))
export const deriveMyKey = (body: DeriveMyKeyBody) => loadBackend().then((b) => b.deriveMyKey(body))
export const rotateMyKey = (id: string) => loadBackend().then((b) => b.rotateMyKey({ id }))
export const narrowMyKey = (body: NarrowMyKeyBody) => loadBackend().then((b) => b.narrowMyKey(body))
export const disableMyKey = (id: string) => loadBackend().then((b) => b.disableMyKey({ id }))

export const createBudget = (body: CreateBudgetBody) => loadBackend().then((b) => b.createBudget(body))
export const updateBudget = (body: UpdateBudgetBody) => loadBackend().then((b) => b.updateBudget(body))
export const deleteBudget = (id: string) => loadBackend().then((b) => b.deleteBudget({ id }))
export const resetBudget = (id: string) => loadBackend().then((b) => b.resetBudget({ id }))
export const createMyBudget = (body: CreateMyBudgetBody) => loadBackend().then((b) => b.createMyBudget(body))
export const updateMyBudget = (body: UpdateMyBudgetBody) => loadBackend().then((b) => b.updateMyBudget(body))
export const deleteMyBudget = (id: string) => loadBackend().then((b) => b.deleteMyBudget({ id }))
export const resetMyBudget = (id: string) => loadBackend().then((b) => b.resetMyBudget({ id }))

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

export const changeMyPassword = (body: ChangePasswordBody): Promise<void> => trackPasswordChange(async () => (await loadBackend()).changeMyPassword(body))

async function oneShot<T>(read: (backend: Backend) => Promise<T>, epoch?: number): Promise<T> {
  if (epoch !== undefined && currentEpoch() !== epoch) throw superseded()
  const hold = activeHold()
  if (hold) throw { code: hold.code, status: 403, held: true }
  return read(await loadBackend())
}

export const codexLoginStatus = (session: string, opts?: ReadOptions) => oneShot((b) => b.codexLoginStatus({ session }, opts))

export const readAccount = (id: string, opts?: ReadOptions & { epoch?: number }) => oneShot((b) => b.account(id, opts?.signal ? { signal: opts.signal } : undefined), opts?.epoch)

export const accountExists = (id: string, opts?: ReadOptions & { epoch?: number }) =>
  readAccount(id, opts)
    .then(() => true)
    .catch((e: unknown) => {
      if ((e as { code?: string }).code === 'account_not_found') return false
      throw e
    })

export const readCall = (ref: string, opts?: ReadOptions) => oneShot((b) => b.call(ref, opts?.signal ? { signal: opts.signal } : undefined))

export const readMyCall = (ref: string, opts?: ReadOptions) => oneShot((b) => b.myCall(ref, opts?.signal ? { signal: opts.signal } : undefined))

export const exportReaders = {
  stats: (query: StatsQuery, signal: AbortSignal) => oneShot((b) => b.callsStats(query, { signal })),
  status: (signal: AbortSignal) => oneShot((b) => b.status({ signal })),
}

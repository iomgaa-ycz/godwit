import { afterEach, expect, test, vi } from 'vitest'
import { teamAnswer } from '../mock/contract/wire'
import { createWorld } from '../mock/contract/world'
import { EVENT_IDS } from '../mock/contract/events'
import type { AdminApi, CallsQuery, EventsQuery, StatsQuery } from './api'
import type { AccountBody, AccountRow, CodexReloginBody, CodexStartBody, CreateAccountBody, SessionBody, UpdateAccountBody } from './contract'
import { asFailure, blockKey, failureCode } from './errors'
import { backend as fakeBackend, routes as fakeRoutes } from './fake'
import { routes as httpRoutes, backend as httpBackend } from './http'
import { countBuckets, groupAccounts } from './views/accounts'
import { planWrite, type WriteKind } from './views/writes'

afterEach(() => vi.unstubAllGlobals())

const json = <T>(v: unknown): T => JSON.parse(JSON.stringify(v))
const sent = (init: RequestInit): unknown => (typeof init.body === 'string' ? JSON.parse(init.body) : undefined)

function serve(world: AdminApi, requests: string[]): (url: string, init?: RequestInit) => Promise<Response> {
  return async (url, init = {}) => {
    const method = init.method ?? 'GET'
    requests.push(`${method} ${url}`)
    const u = new URL(url, 'http://gateway.test')
    const path = u.pathname.replace('/admin/v1', '')
    const body = sent(init)
    const answer = async (): Promise<unknown> => {
      const team = teamAnswer(world, method, url, body)
      if (team) return team
      if (method === 'POST') {
        switch (path) {
          case '/accounts/clear-cooldown': return world.clearCooldown(json<AccountBody>(body))
          case '/accounts/restore': return world.restore(json<AccountBody>(body))
          case '/accounts/refresh-models': return world.refreshModels(json<AccountBody>(body))
          case '/accounts/create': return world.createAccount(json<CreateAccountBody>(body))
          case '/accounts/update': return world.updateAccount(json<UpdateAccountBody>(body))
          case '/accounts/delete': return world.deleteAccount(json<AccountBody>(body))
          case '/reload': return world.reload()
          case '/codex/login/start': return world.startCodexLogin(json<CodexStartBody>(body))
          case '/codex/login/relogin': return world.startCodexRelogin(json<CodexReloginBody>(body))
          case '/codex/login/status': return world.codexLoginStatus(json<SessionBody>(body))
          case '/codex/login/cancel': return world.cancelCodexLogin(json<SessionBody>(body))
        }
      } else {
        const id = /^\/(accounts|calls|events)\/([^/]+)$/.exec(path)
        switch (path) {
          case '/status': return world.status()
          case '/config': return world.config()
          case '/plugins': return world.plugins()
          case '/capabilities': return world.capabilities()
          case '/accounts': return world.accounts()
          case '/presets': return world.presets()
          case '/counters': return world.counters()
          case '/pricing': return world.pricing()
          case '/calls': return world.calls(json<CallsQuery>(Object.fromEntries(u.searchParams)))
          case '/calls/stats': return world.callsStats(json<StatsQuery>(Object.fromEntries(u.searchParams)))
          case '/events': return world.events(json<EventsQuery>(Object.fromEntries(u.searchParams)))
        }
        if (id?.[1] === 'accounts') return world.account(decodeURIComponent(id[2] ?? ''))
        if (id?.[1] === 'calls') return world.call(decodeURIComponent(id[2] ?? ''))
        if (id?.[1] === 'events') return world.event(decodeURIComponent(id[2] ?? ''))
      }
      throw new Error(`no such route ${method} ${path}`)
    }
    try {
      return new Response(JSON.stringify(await answer()), { status: 200 })
    } catch (e) {
      const f = asFailure(e)
      if (!f) throw e
      return new Response(JSON.stringify({ error: { code: f.code, message: f.message ?? 'm' } }), { status: f.status })
    }
  }
}

type Step = [label: string, kind: WriteKind | null, run: (api: AdminApi) => Promise<unknown>]
const created: CreateAccountBody = { account: 'acme', preset: 'glm-coding', definition: { adapter: 'openai-compat', credential: 'sk-test', models: ['glm-5.3'] } }
const price = { currency: 'USD', input: 1_000_000, output: 4_000_000, cache_read: 0, cache_write: 0 }
const STEPS: Step[] = [
  ['status', null, (a) => a.status()],
  ['config', null, (a) => a.config()],
  ['plugins', null, (a) => a.plugins()],
  ['capabilities', null, (a) => a.capabilities()],
  ['accounts', null, (a) => a.accounts()],
  ['account with a file', null, (a) => a.account('glm-main')],
  ['account with a missing file', null, (a) => a.account('ds-empty')],
  ['account not found', null, (a) => a.account('nope')],
  ['presets', null, (a) => a.presets()],
  ['counters', null, (a) => a.counters()],
  ['pricing', null, (a) => a.pricing()],
  ['calls', null, (a) => a.calls({})],
  ['calls without a price', null, (a) => a.calls({ pricing_status: 'unpriced' })],
  ['calls with a cost record', null, (a) => a.calls({ cost_missing: false })],
  ['stats by account', null, (a) => a.callsStats({ dimension: 'account' })],
  ['stats total only', null, (a) => a.callsStats({})],
  ['call not found', null, (a) => a.call('missing')],
  ['event list', null, (a) => a.events({ limit: 5, sort_by: 'end', order: 'desc', period: '7d' })],
  ['event detail', null, (a) => a.event(EVENT_IDS.relay)],
  ['event that is not there', null, (a) => a.event(EVENT_IDS.gone)],
  ['clear cooldown', 'clear', (a) => a.clearCooldown({ account: 'glm-spare' })],
  ['clear cooldown again', 'clear', (a) => a.clearCooldown({ account: 'glm-spare' })],
  ['clear cooldown of nobody', 'clear', (a) => a.clearCooldown({ account: 'nope' })],
  ['reset a breaker', 'reset_breaker', (a) => a.resetBreaker({ account: 'qwen.backup' })],
  ['reset a breaker that is closed', 'reset_breaker', (a) => a.resetBreaker({ account: 'glm-main' })],
  ['reset the breaker of nobody', 'reset_breaker', (a) => a.resetBreaker({ account: 'nope' })],
  ['set a price for every account', 'pricing', (a) => a.setPriceOverride({ upstream_model: 'glm-5.3', expected_revision: null, price })],
  ['set it again without its revision', 'pricing', (a) => a.setPriceOverride({ upstream_model: 'GLM-5.3', expected_revision: null, price })],
  ['set a rate for nobody', 'pricing', (a) => a.setPriceOverride({ account: 'nope', expected_revision: null, price_rate: '0.5' })],
  ['set a price in a currency without a rate', 'pricing', (a) => a.setPriceOverride({ account: 'glm-main', upstream_model: '*', expected_revision: null, price: { ...price, currency: 'JPY' } })],
  ['pricing after a price was set', null, (a) => a.pricing()],
  ['clear the price', 'pricing', (a) => a.deletePriceOverride({ upstream_model: 'glm-5.3', expected_revision: 1 })],
  ['clear it again', 'pricing', (a) => a.deletePriceOverride({ upstream_model: 'glm-5.3', expected_revision: 1 })],
  ['restore', 'restore', (a) => a.restore({ account: 'minimax-a' })],
  ['restore unsupported', 'restore', (a) => a.restore({ account: 'glm-main' })],
  ['refresh models', 'refresh', (a) => a.refreshModels({ account: 'glm-main' })],
  ['refresh models of a codex account', 'refresh', (a) => a.refreshModels({ account: 'codex-a' })],
  ['create', 'create', (a) => a.createAccount(created)],
  ['create again', 'create', (a) => a.createAccount(created)],
  ['create with a bad id', 'create', (a) => a.createAccount({ ...created, account: '.bad' })],
  ['create with an unknown preset', 'create', (a) => a.createAccount({ ...created, account: 'x1', preset: 'nope' })],
  ['create without an adapter', 'create', (a) => a.createAccount({ account: 'x2', definition: {} })],
  ['update', 'update', (a) => a.updateAccount({ account: 'acme', patch: { first_event_wait: 40, proxy: null } })],
  ['update of nobody', 'update', (a) => a.updateAccount({ account: 'nope', patch: {} })],
  ['account after the writes', null, (a) => a.account('acme')],
  ['accounts after the writes', null, (a) => a.accounts()],
  ['delete', 'delete', (a) => a.deleteAccount({ account: 'acme' })],
  ['delete again', 'delete', (a) => a.deleteAccount({ account: 'acme' })],
  ['reload', 'reload', (a) => a.reload()],
  ['codex start', null, (a) => a.startCodexLogin({ account: 'cx', models: ['gpt-5.5-codex'] })],
  ['codex start again', null, (a) => a.startCodexLogin({ account: 'glm-main', models: [] })],
  ['codex status 1', null, (a) => a.codexLoginStatus({ session: 'dev-login-1' })],
  ['codex status 2', null, (a) => a.codexLoginStatus({ session: 'dev-login-1' })],
  ['codex status 3', null, (a) => a.codexLoginStatus({ session: 'dev-login-1' })],
  ['codex cancel after done', null, (a) => a.cancelCodexLogin({ session: 'dev-login-1' })],
  ['codex status of another session', null, (a) => a.codexLoginStatus({ session: 'other' })],
  ['codex relogin', null, (a) => a.startCodexRelogin({ account: 'codex-a' })],
  ['codex relogin of nobody', null, (a) => a.startCodexRelogin({ account: 'nope' })],
  ['codex relogin of a key account', null, (a) => a.startCodexRelogin({ account: 'glm-main' })],
  ['codex relogin status', null, (a) => a.codexLoginStatus({ session: 'dev-relogin-2' })],
  ['codex relogin cancel', null, (a) => a.cancelCodexLogin({ session: 'dev-relogin-2' })],
  ['accounts at the end', null, (a) => a.accounts()],

  ['users', null, (a) => a.teamUsers()],
  ['user', null, (a) => a.teamUser('usr_lin')],
  ['user that is not there', null, (a) => a.teamUser('nope')],
  ['create a user', 'team_user', (a) => a.createUser({ username: 'zhou', role: 'member', password: 'TEST-ONLY-pass-1' })],
  ['create the user again', 'team_user', (a) => a.createUser({ username: 'Zhou', role: 'member', password: 'TEST-ONLY-pass-1' })],
  ['demote the last administrator', 'team_user', (a) => a.changeUserRole({ id: 'usr_dev', role: 'member' })],
  ['promote a member', 'team_user', (a) => a.changeUserRole({ id: 'usr_wei', role: 'admin' })],
  ['reset a password', 'team_user', (a) => a.resetUserPassword({ id: 'usr_lin', password: 'TEST-ONLY-pass-2' })],
  ['enable a user', 'team_user', (a) => a.enableUser({ id: 'usr_old', password: 'TEST-ONLY-pass-3' })],
  ['enable the user again', 'team_user', (a) => a.enableUser({ id: 'usr_old', password: 'TEST-ONLY-pass-3' })],
  ['change what a user may use', 'team_user', (a) => a.changeUserAccess({ id: 'usr_lin', extra_sources: { accounts: ['custom-a'] }, restrict_models: { models: ['glm-5.3'] } })],
  ['groups', null, (a) => a.teamGroups()],
  ['group', null, (a) => a.teamGroup('lab')],
  ['create a group', 'team_group', (a) => a.createGroup({ name: 'new', source_access: { source_tags: ['relay'] }, members: ['usr_wei'] })],
  ['rename the group over another', 'team_group', (a) => a.updateGroup({ name: 'new', new_name: 'lab' })],
  ['rename the group', 'team_group', (a) => a.updateGroup({ name: 'new', new_name: 'newer', description: 'd' })],
  ['delete the group', 'team_group', (a) => a.deleteGroup({ name: 'newer' })],
  ['projects', null, (a) => a.teamProjects()],
  ['project with a slash', null, (a) => a.teamProject('lab/eval')],
  ['create a project', 'team_project', (a) => a.createProject({ name: 'lab/new', max_concurrency: 2 })],
  ['update the project', 'team_project', (a) => a.updateProject({ name: 'lab/new', models: ['glm-5.3'], max_concurrency: null })],
  ['update a project of the configuration', 'team_project', (a) => a.updateProject({ name: 'eval', policy: 'online' })],
  ['grant a membership', 'team_project', (a) => a.grantProjectMember({ user_id: 'usr_lin', project: 'lab/new' })],
  ['revoke a membership', 'team_project', (a) => a.revokeProjectMember({ user_id: 'usr_lin', project: 'lab/new' })],
  ['delete the project', 'team_project', (a) => a.deleteProject({ name: 'lab/new' })],
  ['keys', null, (a) => a.teamKeys({})],
  ['keys of one user, archived ones too', null, (a) => a.teamKeys({ owner: 'usr_lin', include_archived: true })],
  ['key', null, (a) => a.teamKey('key_lin_ci')],
  ['create a key', 'team_key', (a) => a.createKey({ owner_id: 'usr_lin', name: 'k', bound_project: 'beta' })],
  ['create a key outside its owner', 'team_key', (a) => a.createKey({ owner_id: 'usr_lin', name: 'k', bound_project: 'eval' })],
  ['derive a key', 'team_key', (a) => a.deriveKey({ parent_id: 'key_lin_main', name: 'c', projects: ['beta'] })],
  ['derive from a derived key', 'team_key', (a) => a.deriveKey({ parent_id: 'key_lin_ci', name: 'c' })],
  ['rotate a key', 'team_key', (a) => a.rotateKey({ id: 'key_lin_ci' })],
  ['change what a key may do', 'team_key', (a) => a.changeKeyAccess({ id: 'key_lin_main', no_project: 'allow' })],
  ['my sources', null, (a) => a.mySources()],
  ['my projects', null, (a) => a.myProjects()],
  ['my project with a slash', null, (a) => a.myProject('lab/eval')],
  ['a project that is not mine', null, (a) => a.myProject('eval')],
  ['my calls', null, (a) => a.myCalls({ limit: 5, key_id: 'key_lin_main' })],
  ['my calls without a list price', null, (a) => a.myCalls({ list_unpriced: true })],
  ['my statistics', null, (a) => a.myCallsStats({ dimension: 'key_id' })],
  ['my call', null, (a) => a.myCall('100003')],
  ['a call that is not mine', null, (a) => a.myCall('100002')],
  ['my keys', null, (a) => a.myKeys({ include_archived: true })],
  ['my key', null, (a) => a.myKey('key_lin_old')],
  ['a key that is not mine', null, (a) => a.myKey('key_adm_ops')],
  ['create my key', 'my_key', (a) => a.createMyKey({ name: 'k', no_project: 'personal' })],
  ['derive my key', 'my_key', (a) => a.deriveMyKey({ parent_id: 'key_lin_main', name: 'c', bound_project: 'beta' })],
  ['rotate my key', 'my_key', (a) => a.rotateMyKey({ id: 'key_lin_main' })],
  ['narrow my key', 'my_key', (a) => a.narrowMyKey({ id: 'key_lin_main', projects: ['beta'], no_project: 'reject' })],
  ['widen my key', 'my_key', (a) => a.narrowMyKey({ id: 'key_lin_main', projects: ['beta', 'lab/eval'] })],
  ['disable my key', 'my_key', (a) => a.disableMyKey({ id: 'key_lin_main' })],
  ['rotate a disabled key', 'my_key', (a) => a.rotateMyKey({ id: 'key_lin_main' })],
  ['budgets', null, (a) => a.budgets()],
  ['create a budget', 'budget', (a) => a.createBudget({ project: 'beta', metric: 'requests', cap: 0, cycle: 'hours', cycle_hours: 5 })],
  ['create a budget in money', 'budget', (a) => a.createBudget({ metric: 'list_cost', cap: 111, cycle: 'day' })],
  ['create a budget with a broken pattern', 'budget', (a) => a.createBudget({ model_pattern: 're:(', metric: 'tokens', cap: 1, cycle: 'day' })],
  ['create a budget for a disabled key', 'budget', (a) => a.createBudget({ key_id: 'key_lin_old', metric: 'tokens', cap: 1, cycle: 'day' })],
  ['update a budget', 'budget', (a) => a.updateBudget({ id: 'bud_alltoken', cap: 0 })],
  ['update a budget of the configuration', 'budget', (a) => a.updateBudget({ id: 'all-month', cap: 0 })],
  ['reset a budget of the configuration', 'budget', (a) => a.resetBudget({ id: 'all-month' })],
  ['delete a budget', 'budget', (a) => a.deleteBudget({ id: 'bud_alltoken' })],
  ['delete the budget again', 'budget', (a) => a.deleteBudget({ id: 'bud_alltoken' })],
  ['my budgets', null, (a) => a.myBudgets()],
  ['create my budget', 'budget', (a) => a.createMyBudget({ key_id: 'key_lin_ci', metric: 'tokens', cap: 111, cycle: 'week' })],
  ['create my budget on a disabled key', 'budget', (a) => a.createMyBudget({ key_id: 'key_lin_main', metric: 'tokens', cap: 111, cycle: 'week' })],
  ['update my budget', 'budget', (a) => a.updateMyBudget({ id: 'bud_mineci00', enforce: false })],
  ['update a budget an administrator made for me', 'budget', (a) => a.updateMyBudget({ id: 'bud_linday00', cap: 0 })],
  ['reset my budget', 'budget', (a) => a.resetMyBudget({ id: 'bud_mineci00' })],
  ['delete my budget on a disabled key', 'budget', (a) => a.deleteMyBudget({ id: 'bud_mineold0' })],
  ['delete a budget of someone else', 'budget', (a) => a.deleteMyBudget({ id: 'bud_weimonth' })],
  ['disable a key', 'team_key', (a) => a.disableKey({ id: 'key_adm_ops' })],
  ['disable a user', 'team_user', (a) => a.disableUser({ id: 'usr_lin' })],
]

const settle = async (run: () => Promise<unknown>): Promise<{ ok: unknown } | { failed: unknown }> => {
  try {
    return { ok: json(await run()) }
  } catch (e) {
    return { failed: asFailure(e) }
  }
}

test.each([['off', 'off'], ['off', 'on'], ['unpriced', 'on']] as const)('pricing %s and budgets %s: the same samples through the development backend and through HTTP give the same views, failure codes and words', async (pricing, budgets) => {
  const requests: string[] = []
  vi.stubGlobal('fetch', serve(createWorld({ pricing, budgets }), requests))
  const dev = createWorld({ pricing, budgets })
  const failures: string[] = []
  for (const [label, kind, run] of STEPS) {
    const before = requests.length
    const a = await settle(() => run(dev))
    const b = await settle(() => run(httpRoutes))
    expect(b, label).toEqual(a)
    expect(requests.length - before, `${label}: one request, no repeat`).toBe(1)
    if ('failed' in a) {
      const code = failureCode(a.failed)
      failures.push(code)
      expect(failureCode('failed' in b ? b.failed : null), label).toBe(code)
      expect(blockKey('failed' in b ? b.failed : null), label).toBe(blockKey(a.failed))
      if (kind) expect(planWrite(kind, 'acme', 'failed' in b ? b.failed : null), label).toEqual(planWrite(kind, 'acme', a.failed))
    }
  }
  expect(new Set(failures)).toEqual(new Set([...(pricing === 'off' ? ['pricing_unavailable'] : ['price_not_convertible', 'revision_conflict']), ...(budgets === 'off' ? ['budgets_unavailable'] : ['forbidden']), 'account_not_found', 'call_not_found', 'restore_unsupported', 'discovery_unsupported', 'account_exists', 'bad_request', 'unknown_preset', 'invalid_account', 'login_session_not_found', 'event_not_found', 'not_found', 'name_conflict', 'last_admin_protected', 'user_not_disabled', 'config_read_only', 'invalid_scope', 'key_depth_exceeded', 'key_not_active']))
})

test('after the writes of the samples, the six steps that read or cancel a login hit the session that was started, not a missing one', async () => {
  const dev = createWorld()
  const failed: Record<string, unknown> = {}
  for (const [label, , run] of STEPS) {
    const r = await settle(() => run(dev))
    if ('failed' in r) failed[label] = r.failed
  }
  const steps = STEPS.map(([l]) => l)
  for (const label of ['codex status 1', 'codex status 2', 'codex status 3', 'codex cancel after done', 'codex relogin status', 'codex relogin cancel']) {
    expect(steps, label).toContain(label)
    expect(failed[label], label).toBeUndefined()
  }
})

test('the account views are the same on both sides, with the numbers of the sample pool', async () => {
  vi.stubGlobal('fetch', serve(createWorld(), []))
  const viaDev = (await createWorld().accounts()).accounts
  const viaHttp = (await httpRoutes.accounts()).accounts
  const order = (await createWorld().config()).models.map((m) => m.model)
  const words = (rows: AccountRow[]) => ({ buckets: countBuckets(rows), groups: groupAccounts(rows, order).map((g) => [g.key, g.kind, g.callable, g.rows.map((r) => r.id)]) })
  expect(words(viaHttp)).toEqual(words(viaDev))
  expect(words(viaHttp).buckets).toEqual({ normal: 4, resting: 4, attention: 4 })
  expect(viaHttp.find((a) => a.id === 'deepseek-b')?.quota?.balances).toEqual([{ currency: 'CNY', total: '512.00', granted: '12.00', topped_up: '500.00' }])
})

test('the development routes implement every method of AdminApi, and the backends add the session calls', () => {
  const methods: Record<keyof AdminApi, true> = {
    status: true, config: true, plugins: true, capabilities: true, accounts: true, account: true, presets: true, counters: true, pricing: true, calls: true, callsStats: true, call: true, events: true, event: true,
    clearCooldown: true, restore: true, refreshModels: true, reload: true, createAccount: true, updateAccount: true, deleteAccount: true,
    startCodexLogin: true, startCodexRelogin: true, codexLoginStatus: true, cancelCodexLogin: true, myTokens: true, createMyToken: true, revokeMyToken: true,
    teamUsers: true, teamUser: true, createUser: true, changeUserRole: true, resetUserPassword: true, enableUser: true, disableUser: true, changeUserAccess: true,
    teamGroups: true, teamGroup: true, createGroup: true, updateGroup: true, deleteGroup: true,
    teamProjects: true, teamProject: true, createProject: true, updateProject: true, deleteProject: true, grantProjectMember: true, revokeProjectMember: true,
    teamKeys: true, teamKey: true, createKey: true, deriveKey: true, rotateKey: true, changeKeyAccess: true, disableKey: true,
    mySources: true, myProjects: true, myProject: true, myCalls: true, myCallsStats: true, myCall: true,
    myKeys: true, myKey: true, createMyKey: true, deriveMyKey: true, rotateMyKey: true, narrowMyKey: true, disableMyKey: true,
    budgets: true, createBudget: true, updateBudget: true, deleteBudget: true, resetBudget: true,
    myBudgets: true, createMyBudget: true, updateMyBudget: true, deleteMyBudget: true, resetMyBudget: true,
    resetBreaker: true, setPriceOverride: true, deletePriceOverride: true, liveStream: true, myLiveStream: true,
  }
  const names = Object.keys(methods).sort()
  expect(names).toHaveLength(83)
  expect(Object.keys(fakeRoutes).sort()).toEqual(names)
  expect(Object.keys(httpRoutes).sort()).toEqual(names)
  for (const name of names) expect(typeof fakeRoutes[name as keyof AdminApi], name).toBe('function')
  for (const backend of [fakeBackend, httpBackend]) {
    for (const name of [...names, 'bootstrap', 'changeMyPassword', 'signIn', 'signOut', 'probeSession', 'confirmSession']) expect(backend, name).toHaveProperty(name)
  }
})

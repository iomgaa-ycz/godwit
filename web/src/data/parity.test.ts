import { afterEach, expect, test, vi } from 'vitest'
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

/** The development gateway behind HTTP: each request is routed by method and path to one world method, and its answer or failure goes out as the wire carries it. */
function serve(world: AdminApi, requests: string[]): (url: string, init?: RequestInit) => Promise<Response> {
  return async (url, init = {}) => {
    const method = init.method ?? 'GET'
    requests.push(`${method} ${url}`)
    const u = new URL(url, 'http://gateway.test')
    const path = u.pathname.replace('/admin/v1', '')
    const body = sent(init)
    const answer = async (): Promise<unknown> => {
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
  ['calls', null, (a) => a.calls({})],
  ['stats by account', null, (a) => a.callsStats({ dimension: 'account' })],
  ['stats total only', null, (a) => a.callsStats({})],
  ['call not found', null, (a) => a.call('missing')],
  ['event list', null, (a) => a.events({ limit: 5, sort_by: 'end', order: 'desc', period: '7d' })],
  ['event detail', null, (a) => a.event(EVENT_IDS.relay)],
  ['event that is not there', null, (a) => a.event(EVENT_IDS.gone)],
  ['clear cooldown', 'clear', (a) => a.clearCooldown({ account: 'glm-spare' })],
  ['clear cooldown again', 'clear', (a) => a.clearCooldown({ account: 'glm-spare' })],
  ['clear cooldown of nobody', 'clear', (a) => a.clearCooldown({ account: 'nope' })],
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
]

const settle = async (run: () => Promise<unknown>): Promise<{ ok: unknown } | { failed: unknown }> => {
  try {
    return { ok: json(await run()) }
  } catch (e) {
    return { failed: asFailure(e) }
  }
}

test('the same samples through the development backend and through HTTP give the same views, failure codes and words', async () => {
  const requests: string[] = []
  vi.stubGlobal('fetch', serve(createWorld(), requests))
  const dev = createWorld()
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
  expect(new Set(failures)).toEqual(new Set(['account_not_found', 'call_not_found', 'restore_unsupported', 'discovery_unsupported', 'account_exists', 'bad_request', 'unknown_preset', 'invalid_account', 'login_session_not_found', 'event_not_found']))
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
    status: true, config: true, plugins: true, capabilities: true, accounts: true, account: true, presets: true, counters: true, calls: true, callsStats: true, call: true, events: true, event: true,
    clearCooldown: true, restore: true, refreshModels: true, reload: true, createAccount: true, updateAccount: true, deleteAccount: true,
    startCodexLogin: true, startCodexRelogin: true, codexLoginStatus: true, cancelCodexLogin: true, myTokens: true, createMyToken: true, revokeMyToken: true,
  }
  const names = Object.keys(methods).sort()
  expect(names).toHaveLength(27)
  expect(Object.keys(fakeRoutes).sort()).toEqual(names)
  expect(Object.keys(httpRoutes).sort()).toEqual(names)
  for (const name of names) expect(typeof fakeRoutes[name as keyof AdminApi], name).toBe('function')
  for (const backend of [fakeBackend, httpBackend]) {
    for (const name of [...names, 'bootstrap', 'changeMyPassword', 'signIn', 'signOut', 'probeSession', 'confirmSession']) expect(backend, name).toHaveProperty(name)
  }
})

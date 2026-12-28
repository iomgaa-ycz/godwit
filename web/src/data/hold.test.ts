import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

const U = {
  presets: '/admin/v1/presets',
  capabilities: '/admin/v1/capabilities',
  accounts: '/admin/v1/accounts',
  status: '/admin/v1/status',
  config: '/admin/v1/config',
  calls: '/admin/v1/calls',
  clear: '/admin/v1/accounts/clear-cooldown',
  refresh: '/admin/v1/accounts/refresh-models',
  signOut: '/admin/v1/sign-out',
}
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const fail = (status: number, code: string) => json(status, { error: { code, message: 'm' } })
const accounts = (tag: string) => ({ snapshot_at: tag, discovery_storage: 'memory', accounts: [] })
const BODY: Record<string, unknown> = {
  [U.presets]: { presets: [] },
  [U.capabilities]: { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] },
  [U.accounts]: accounts('old'),
  [U.status]: { version: 'v', process_start: 'p', snapshot_at: 's', in_flight: 0, queued: 0, accounts: { total: 0, callable: 0, needs_person: [] }, models_without_callable: [], running_projects: [], last_reload: null },
  [U.config]: { config_path: 'c', accounts_dir: 'a', listen: 'l', models: [], policies: [], keys: [], auth_plugins: [], keys_listed: true, keys_complete: true, byok: false, proxy_set: false, forward_all_headers: false, expose_account_headers: false, records: {} },
  [U.clear]: { account: 'a', cleared: { account_cooldown: true, model_cooldowns: 0 }, remaining: {} },
}
const ok = (url: string) => json(200, BODY[url])
const BANS = ['banned', 'insecure_transport', 'cross_origin', 'remote_disabled']
beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

interface Req {
  url: string
  aborted: boolean
  answer(r: Response | Error): void
}
/** A fresh module graph over a fetch double. A URL without an `auto` answer stays pending until `answer` is called. */
async function rig() {
  vi.resetModules()
  const session = await import('./session')
  const backend = await import('./backend')
  const http = await import('./http')
  const poll = await import('./poll')
  const hooks = await import('./hooks')
  backend.injectBackend(http.backend)
  const reqs: Req[] = []
  const auto = new Map<string, () => Response | Error>()
  vi.stubGlobal('fetch', (url: string, init: RequestInit = {}) =>
    new Promise<Response>((resolve, reject) => {
      const req: Req = { url, aborted: false, answer: (r) => (r instanceof Error ? reject(r) : resolve(r)) }
      init.signal?.addEventListener('abort', () => {
        req.aborted = true
        reject(new DOMException('aborted', 'AbortError'))
      })
      reqs.push(req)
      const a = auto.get(url)
      if (a) req.answer(a())
    }),
  )
  const to = (url: string) => reqs.filter((q) => q.url === url)
  const client = new QueryClient({ defaultOptions: { queries: { retry: hooks.shouldRetryQuery, refetchOnWindowFocus: hooks.shouldRefetchOnFocus } } })
  const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, children)
  const effects = { resets: 0, navs: 0 }
  session.setSessionEffects({ reset: () => effects.resets++, navigate: () => effects.navs++ })
  auto.set(U.presets, () => ok(U.presets))
  auto.set(U.capabilities, () => ok(U.capabilities))
  await session.ensureSession('/')
  const flush = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms))
  const ban = async (code = 'banned') => {
    auto.set(U.accounts, () => fail(403, code))
    await expect(http.routes.accounts()).rejects.toMatchObject({ code, status: 403 })
    auto.delete(U.accounts)
  }
  return { session, http, poll, hooks, reqs, auto, to, client, wrapper, effects, flush, ban }
}
type Rig = Awaited<ReturnType<typeof rig>>

test.each(BANS)('a %s answer holds every read: mounts, queued retries, poll timers, ledger retries and focus refetches send nothing', async (code) => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  r.auto.set(U.config, () => fail(500, 'internal_error'))
  r.auto.set(U.calls, () => fail(503, 'ledger_not_ready'))
  renderHook(() => ({ status: r.hooks.useStatus({ every: 3000 }), config: r.hooks.useConfig(), calls: r.hooks.useCallList({}) }), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.to(U.config)).toHaveLength(1)
  await r.ban(code)
  expect(r.poll.activeHold()?.code).toBe(code)
  const sent = r.reqs.length
  renderHook(() => r.hooks.useAccounts(), { wrapper: r.wrapper })
  await r.flush(120_000)
  focusManager.setFocused(false)
  focusManager.setFocused(true)
  await r.flush(1000)
  expect(r.reqs).toHaveLength(sent)
  for (const key of ['accounts', 'config']) expect(r.client.getQueryState([key, {}])?.error).toMatchObject({ code, status: 403, held: true })
  expect(r.client.getQueryData(['status', {}])).toBeDefined()
})

test.each([
  ['the block retry', (r: Rig) => r.poll.retryHold()],
  ['a probe that went out during the hold', (r: Rig) => r.http.backend.probeSession()],
  ['a user write sent during the hold', (r: Rig) => r.http.routes.clearCooldown({ account: 'a' })],
])('%s lifts the hold, counts a recovery, and makes every mounted query read again', async (_name, lift) => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  r.auto.set(U.clear, () => ok(U.clear))
  renderHook(() => r.hooks.useStatus(), { wrapper: r.wrapper })
  await r.flush(100)
  await r.ban()
  const generation = r.poll.pollGeneration()
  await act(async () => {
    await lift(r)
  })
  await r.flush(100)
  expect(r.poll.activeHold()).toBeNull()
  expect(r.poll.pollGeneration()).toBe(generation + 1)
  expect(r.to(U.status)).toHaveLength(2)
})

test('a write through useWrite that succeeds during a hold reads each mounted key once: the recovery covers the matrix refresh', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  r.auto.set(U.accounts, () => ok(U.accounts))
  r.auto.set(U.clear, () => ok(U.clear))
  const { result } = renderHook(
    () => ({ status: r.hooks.useStatus(), accounts: r.hooks.useAccounts(), write: r.hooks.useWrite('clear', () => 'a', () => r.http.routes.clearCooldown({ account: 'a' })) }),
    { wrapper: r.wrapper },
  )
  await r.flush(100)
  await r.ban()
  await act(async () => {
    await result.current.write[0]()
  })
  await r.flush(100)
  expect(r.poll.activeHold()).toBeNull()
  expect(r.to(U.status).filter((q) => !q.aborted)).toHaveLength(2)
  // the accounts list: the first read, the request that was refused, and one read after the recovery
  expect(r.to(U.accounts).filter((q) => !q.aborted)).toHaveLength(3)
  expect(r.to(U.status).concat(r.to(U.accounts)).filter((q) => q.aborted)).toHaveLength(0)
})

test('a recovery started by someone else while a write is in flight does not stand in for that write: its keys are read again after it answers', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  const { result } = renderHook(
    () => ({ status: r.hooks.useStatus(), write: r.hooks.useWrite('clear', () => 'a', () => r.http.routes.clearCooldown({ account: 'a' })) }),
    { wrapper: r.wrapper },
  )
  await r.flush(100)
  await r.ban()
  let done: Promise<unknown> = Promise.resolve()
  act(() => {
    done = result.current.write[0]()
  })
  await r.flush(10)
  await act(async () => {
    await r.poll.retryHold()
  })
  await r.flush(100)
  expect(r.to(U.status)).toHaveLength(2)
  await act(async () => {
    r.to(U.clear)[0].answer(ok(U.clear))
    await done
  })
  await r.flush(100)
  expect(r.to(U.status).filter((q) => !q.aborted)).toHaveLength(3)
})

test('two writes in flight in one hold: the one whose answer lifted it covers itself, the other still reads its own keys after it answers', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  const { result } = renderHook(
    () => ({
      status: r.hooks.useStatus(),
      a: r.hooks.useWrite('clear', () => 'a', () => r.http.routes.clearCooldown({ account: 'a' })),
      b: r.hooks.useWrite('clear', () => 'b', () => r.http.routes.clearCooldown({ account: 'b' })),
    }),
    { wrapper: r.wrapper },
  )
  await r.flush(100)
  await r.ban()
  let doneA: Promise<unknown> = Promise.resolve()
  let doneB: Promise<unknown> = Promise.resolve()
  act(() => {
    doneA = result.current.a[0]()
  })
  await r.flush(10)
  act(() => {
    doneB = result.current.b[0]()
  })
  await r.flush(10)
  await act(async () => {
    r.to(U.clear)[0].answer(ok(U.clear))
    await doneA
  })
  await r.flush(100)
  const afterA = r.to(U.status).filter((q) => !q.aborted).length
  await act(async () => {
    r.to(U.clear)[1].answer(ok(U.clear))
    await doneB
  })
  await r.flush(100)
  expect(r.to(U.status).filter((q) => !q.aborted)).toHaveLength(afterA + 1)
})

test('an ordinary read that succeeds and the passing of time do not lift the hold; ensureSession with a fresh lastOk sends no probe and lifts nothing', async () => {
  const r = await rig()
  const before = r.to(U.capabilities).length
  await r.ban()
  r.auto.set(U.config, () => ok(U.config))
  await r.http.routes.config()
  await r.session.ensureSession('/here')
  await r.flush(40_000)
  expect(r.to(U.capabilities)).toHaveLength(before)
  expect(r.poll.activeHold()).not.toBeNull()
  await r.flush(0)
  await r.session.ensureSession('/here')
  expect(r.to(U.capabilities)).toHaveLength(before + 1)
  expect(r.poll.activeHold()).toBeNull()
})

test('a probe or a write sent before the hold and answered after it only shows its own result', async () => {
  const r = await rig()
  r.auto.delete(U.capabilities)
  const probe = r.http.backend.probeSession()
  const write = r.http.routes.clearCooldown({ account: 'a' })
  const refused = r.http.routes.refreshModels({ account: 'a' })
  await r.ban()
  r.to(U.capabilities).at(-1)?.answer(ok(U.capabilities))
  r.to(U.clear)[0].answer(ok(U.clear))
  r.to(U.refresh)[0].answer(fail(409, 'generation_changed'))
  await expect(probe).resolves.toEqual(BODY[U.capabilities])
  await expect(write).resolves.toMatchObject({ account: 'a' })
  await expect(refused).rejects.toEqual({ code: 'generation_changed', status: 409 })
  expect(r.poll.activeHold()?.code).toBe('banned')
})

test('a write refused during a hold leaves that hold as it is; a refused write outside a hold starts one and marks nothing stale', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  renderHook(() => r.hooks.useStatus(), { wrapper: r.wrapper })
  const write = renderHook(() => r.hooks.useWrite('clear', (id: string) => id, (id: string) => r.http.routes.clearCooldown({ account: id })), { wrapper: r.wrapper })
  await r.flush(100)
  r.auto.set(U.clear, () => fail(403, 'cross_origin'))
  await act(() => write.result.current[0]('a'))
  await r.flush(100)
  expect(r.poll.activeHold()?.code).toBe('cross_origin')
  expect(write.result.current[1]).toMatchObject({ error: 'cross_origin', cls: 'N' })
  expect(r.to(U.status)).toHaveLength(1)
  r.auto.set(U.clear, () => fail(403, 'banned'))
  await expect(r.http.routes.clearCooldown({ account: 'a' })).rejects.toMatchObject({ code: 'banned' })
  expect(r.poll.activeHold()?.code).toBe('cross_origin')
  expect(r.client.getQueryData(['status', {}])).toBeDefined()
})

test('a new session clears the hold without cancelling or invalidating anything; a sign-out that fails leaves a late ban free to hold again', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  r.auto.set(U.signOut, () => new TypeError('offline'))
  renderHook(() => r.hooks.useStatus(), { wrapper: r.wrapper })
  await r.flush(100)
  await r.ban()
  const cancel = vi.spyOn(r.client, 'cancelQueries')
  await act(() => r.session.signOut())
  expect(r.session.sessionSnapshot().signOutFailed).toBe(true)
  expect(r.poll.activeHold()).toBeNull()
  await r.flush(100)
  expect(cancel).not.toHaveBeenCalled()
  expect(r.to(U.status)).toHaveLength(1)
  await r.ban('cross_origin')
  expect(r.poll.activeHold()?.code).toBe('cross_origin')
})

test('a read answered after a ban of the same generation is dropped: no cache change, no error state', async () => {
  const r = await rig()
  r.client.setQueryData(['config', {}], BODY[U.config])
  const page = renderHook(() => ({ status: r.hooks.useStatus(), config: r.hooks.useConfig() }), { wrapper: r.wrapper })
  await r.flush(100)
  await act(async () => void page.result.current.config.refetch())
  await r.flush(100)
  r.to(U.status)[0].answer(fail(403, 'banned'))
  await r.flush(100)
  r.to(U.config)[0].answer(json(200, { ...(BODY[U.config] as object), listen: 'NEW' }))
  await r.flush(100)
  expect(r.poll.activeHold()?.code).toBe('banned')
  expect(r.client.getQueryState(['config', {}])).toMatchObject({ data: { listen: 'l' }, status: 'success', fetchStatus: 'idle', error: null })
})

test('a ban that arrives late cannot hold: not after a recovery, not for a request of an older session', async () => {
  const r = await rig()
  const early = r.http.routes.config()
  await r.ban()
  await r.poll.retryHold()
  r.to(U.config)[0].answer(fail(403, 'banned'))
  await expect(early).rejects.toSatisfy(r.session.isSuperseded)
  expect(r.poll.activeHold()).toBeNull()
  const older = r.http.routes.config()
  r.auto.set(U.signOut, () => new TypeError('offline'))
  await r.session.signOut()
  r.to(U.config)[1].answer(fail(403, 'banned'))
  await expect(older).rejects.toSatisfy(r.session.isSuperseded)
  expect(r.poll.activeHold()).toBeNull()
})

test('the first read of a page load, sent before any session exists, is not dropped as stale', async () => {
  const r = await rig()
  r.auto.set(U.accounts, () => ok(U.accounts))
  vi.resetModules()
  const session = await import('./session')
  const http = await import('./http')
  expect(session.sessionSnapshot().hasSession).toBe(false)
  await expect(http.routes.accounts()).resolves.toMatchObject({ snapshot_at: 'old' })
  expect(session.sessionSnapshot().phase).toBe('in')
})

test('401 does not look at the generation: concurrent 401s end the session once; the first caller gets the 401, the later one is superseded', async () => {
  const r = await rig()
  const first = r.http.routes.config()
  const second = r.http.routes.accounts()
  await r.ban()
  r.to(U.config)[0].answer(fail(401, 'unauthorized'))
  r.to(U.accounts)[0].answer(fail(401, 'unauthorized'))
  await expect(first).rejects.toEqual({ code: 'unauthorized', status: 401 })
  await expect(second).rejects.toSatisfy(r.session.isSuperseded)
  expect(r.effects).toEqual({ resets: 1, navs: 1 })
  expect(r.session.sessionSnapshot().phase).toBe('out')
})

test('a hold that ends while a first read is in flight reads again as a new generation and keeps only the new answer', async () => {
  const r = await rig()
  renderHook(() => ({ config: r.hooks.useConfig(), accounts: r.hooks.useAccounts() }), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.to(U.accounts)).toHaveLength(1)
  r.to(U.config)[0].answer(fail(403, 'banned'))
  await r.flush(100)
  await act(async () => void r.poll.retryHold())
  await r.flush(100)
  expect(r.to(U.accounts)).toHaveLength(2)
  expect(r.to(U.accounts)[0].aborted).toBe(true)
  r.to(U.accounts)[1].answer(json(200, accounts('new')))
  await r.flush(100)
  expect(r.client.getQueryData(['accounts', {}])).toMatchObject({ snapshot_at: 'new' })
})

test('a retry Query had already queued before the ban never goes out while the ban holds', async () => {
  const r = await rig()
  r.auto.set(U.config, () => fail(500, 'internal_error'))
  renderHook(() => r.hooks.useConfig(), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.to(U.config)).toHaveLength(1)
  r.auto.set(U.status, () => fail(403, 'banned'))
  renderHook(() => r.hooks.useStatus(), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.poll.activeHold()?.code).toBe('banned')
  await r.flush(120_000)
  expect(r.to(U.config)).toHaveLength(1)
})

test('a write sent during one hold and answered after that hold ended and another began does not lift the new hold', async () => {
  const r = await rig()
  await r.ban()
  const write = r.http.routes.clearCooldown({ account: 'a' })
  await act(async () => void (await r.poll.retryHold()))
  expect(r.poll.activeHold()).toBeNull()
  await r.ban('cross_origin')
  r.to(U.clear)[0].answer(ok(U.clear))
  await expect(write).resolves.toMatchObject({ account: 'a' })
  expect(r.poll.activeHold()?.code).toBe('cross_origin')
})

const LOGIN_STATUS = '/admin/v1/codex/login/status'
const login = (status: string) => json(200, { session: 's', account: 'a', status })

test('what is read ahead of a page is asked once while its answer stands, and not at all under a ban, before the session is known or after it ended', async () => {
  const r = await rig()
  r.auto.set(U.status, () => ok(U.status))
  const ahead = async () => {
    r.hooks.readAhead(r.client, [r.hooks.reads.status()])
    await r.flush(10)
    return r.to(U.status).length
  }
  expect([await ahead(), await ahead()]).toEqual([1, 1])
  await r.flush(6_000)
  expect(await ahead()).toBe(2)
  await r.flush(6_000)
  await r.ban()
  expect(await ahead()).toBe(2)
  await act(() => r.http.backend.probeSession().then(() => undefined))
  await r.flush(6_000)
  const lifted = await ahead()
  expect(lifted).toBeGreaterThan(2)
  await r.flush(6_000)
  r.auto.set(U.accounts, () => fail(401, 'unauthorized'))
  await expect(r.http.routes.accounts()).rejects.toMatchObject({ status: 401 })
  expect(r.session.sessionSnapshot().phase).toBe('out')
  expect(await ahead()).toBe(lifted)

  vi.resetModules()
  const hooks = await import('./hooks')
  const session = await import('./session')
  expect(session.sessionSnapshot().phase).toBe('unknown')
  hooks.readAhead(r.client, [hooks.reads.config()])
  await r.flush(10)
  expect(r.to(U.config)).toHaveLength(0)
})

test('the login status is a read: an answer from before a ban is dropped, a 403 holds, a 401 still ends the session, an abort is no failure', async () => {
  const r = await rig()
  // Sent before the ban, answered after it: the dropped answer must not reach the dialog as a done login.
  const early = r.http.routes.codexLoginStatus({ session: 's' })
  await r.ban()
  r.to(LOGIN_STATUS)[0].answer(login('done'))
  await expect(early).rejects.toSatisfy(r.session.isSuperseded)
  await r.poll.retryHold()
  // A 403 of its own holds like any other read.
  const refused = r.http.routes.codexLoginStatus({ session: 's' })
  r.to(LOGIN_STATUS)[1].answer(fail(403, 'banned'))
  await expect(refused).rejects.toMatchObject({ code: 'banned', status: 403 })
  expect(r.poll.activeHold()?.code).toBe('banned')
  await r.poll.retryHold()
  // An abort is a cancel, not a failure of the gateway.
  const abort = new AbortController()
  const aborted = r.http.routes.codexLoginStatus({ session: 's' }, { signal: abort.signal })
  abort.abort()
  await expect(aborted).rejects.toSatisfy(r.session.isSuperseded)
  expect(r.to(LOGIN_STATUS)[2].aborted).toBe(true)
  // A 401 is answered by the session even when a ban came in between.
  const expired = r.http.routes.codexLoginStatus({ session: 's' })
  await r.ban()
  r.to(LOGIN_STATUS)[3].answer(fail(401, 'unauthorized'))
  await expect(expired).rejects.toEqual({ code: 'unauthorized', status: 401 })
  expect(r.effects).toEqual({ resets: 1, navs: 1 })
})

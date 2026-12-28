import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { AccountsAnswer } from '../data/contract'

type Kind = 'ok' | 'U' | 'J' | 'N' | 'S' | 'F'
interface Call {
  url: string
  init: RequestInit
  done: boolean
  taken?: boolean
  /** The session phase at the moment the request went out. */
  phase: string
  settle: (r: Response | Error) => void
}
const CAPS_BODY = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] }
const BODY: Record<string, unknown> = { '/admin/v1/capabilities': CAPS_BODY, '/admin/v1/presets': { presets: [] }, '/admin/v1/accounts': { snapshot_at: '2030-01-01T00:00:00Z', discovery_storage: 'memory', accounts: [] }, '/admin/v1/sign-in': { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false }, '/admin/v1/sign-out': { result: 'signed_out' } }
const answerOf = (kind: Kind, url: string): Response | Error =>
  ({
    ok: () => new Response(JSON.stringify(BODY[url]), { status: 200 }),
    U: () => new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'm' } }), { status: 401 }),
    J: () => new Response('<html>', { status: 401 }),
    S: () => new Response('down', { status: 503 }),
    F: () => new Response(JSON.stringify({ error: { code: 'banned', message: 'm' } }), { status: 403 }),
    N: () => new TypeError('offline'),
  })[kind]()

// Answers an automatic poll gets while a test lets the page run on its own.
const AUTO: Record<string, unknown> = {
  '/admin/v1/status': { version: 'v', process_start: '2030-01-01T00:00:00Z', snapshot_at: '2030-01-01T00:00:00Z', in_flight: 0, queued: 0, accounts: { total: 0, callable: 0, needs_person: [] }, models_without_callable: [], running_projects: [], last_reload: null },
  '/admin/v1/accounts': { snapshot_at: '2030-01-01T00:00:00Z', discovery_storage: 'memory', accounts: [] },
}
const PROBE = '/admin/v1/capabilities'
const SESSION_CALLS = new Set(['/admin/v1/sign-in', '/admin/v1/sign-out'])
// The routes the shell and the pages declare for reading by path; an id route is one segment under accounts, calls or events.
const DECLARED = new Set(['/admin/v1/status', '/admin/v1/config', '/admin/v1/plugins', '/admin/v1/presets', '/admin/v1/accounts', '/admin/v1/calls', '/admin/v1/calls/stats', '/admin/v1/events'])
const WRITES = new Set(['create', 'update', 'delete', 'clear-cooldown', 'restore', 'refresh-models'])
const declared = (url: string): boolean => {
  const path = url.split('?')[0]!
  const id = /^\/admin\/v1\/(accounts|calls|events)\/([^/]+)$/.exec(path)
  return DECLARED.has(path) || (id !== null && !WRITES.has(id[2]!))
}
const tick = () => new Promise((r) => setTimeout(r, 0))
const unmounts: (() => void)[] = []
const visibility = (state: 'visible' | 'hidden') => Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state })

async function app(path: string) {
  vi.resetModules()
  const calls: Call[] = []
  let phaseNow = () => 'unknown'
  const auto = { on: false }
  vi.stubGlobal('fetch', (url: string, init: RequestInit) => new Promise((resolve, reject) => {
    const call: Call = { url, init, done: false, phase: phaseNow(), settle: (r) => (r instanceof Error ? reject(r) : resolve(r)) }
    calls.push(call)
    if (auto.on && url in AUTO) {
      call.done = true
      call.settle(new Response(JSON.stringify(AUTO[url]), { status: 200 }))
    }
  }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const { router } = await import('./router')
  const guard = await import('./session')
  const data = await import('../data')
  const backend = await import('../data/backend')
  const http = await import('../data/http')
  const accountAction = await import('../components/data/AccountAction')
  const { TooltipProvider } = await import('../components/ui/tooltip')
  backend.injectBackend(http.backend)
  phaseNow = () => data.sessionSnapshot().phase
  const client = new QueryClient({ defaultOptions: { queries: { retry: data.shouldRetryQuery, refetchOnWindowFocus: data.shouldRefetchOnFocus } } })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  const history = { push: vi.spyOn(router.history, 'push'), replace: vi.spyOn(router.history, 'replace') }
  unmounts.push(guard.installSessionGuard(router, client))
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const hits = () => [...history.push.mock.calls, ...history.replace.mock.calls].filter((c) => String(c[0]).includes('/sign-in')).length
  // `from` is the issue number of the request wanted (`calls.length` before the call that sends it): a page may have sent the same URL before.
  const take = async (url: string, from = 0) => {
    for (let i = 0; i < 100; i++) {
      const c = calls.find((x, at) => at >= from && x.url === url && !x.done && !x.taken)
      if (c) return Object.assign(c, { taken: true })
      await tick()
    }
    throw new Error(`no request to ${url}`)
  }
  const deliver = async (c: Call, kind: Kind) => {
    c.done = true
    await act(async () => {
      c.settle(answerOf(kind, c.url))
      await tick()
      await tick()
    })
  }
  const reply = async (kind: Kind, url = PROBE, from = 0) => deliver(await take(url, from), kind)
  const probes = () => calls.filter((c) => c.url === PROBE)
  /** The requests the shell and the pages sent on their own. */
  const reads = () => calls.filter((c) => c.url !== PROBE && !SESSION_CALLS.has(c.url))
  /** Only declared routes, only once the session is `in`, and never before the first probe. */
  const readsAreSound = () => {
    const first = calls.findIndex((c) => c.url === PROBE)
    for (const c of reads()) {
      expect(declared(c.url), c.url).toBe(true)
      expect(c.phase, c.url).toBe('in')
      expect(calls.indexOf(c), c.url).toBeGreaterThan(first)
    }
  }
  const where = () => router.history.location.href
  return { router, client, calls, data, backend, http, guard, accountAction, hits, take, deliver, reply, where, history, probes, reads, readsAreSound, auto }
}
const age = (ms = 31_000) => vi.setSystemTime(Date.now() + ms)
const login = async (t: Awaited<ReturnType<typeof app>>) => {
  await t.reply('ok')
  await screen.findByRole('button', { name: '退出登录' })
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(2_000_000)
})
afterEach(() => {
  cleanup()
  unmounts.splice(0).forEach((u) => u())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(document, 'visibilityState')
})

test('an anonymous deep link is sent to the sign-in page once, with next, and no expiry notice', async () => {
  const t = await app('/calls?result=unsaved')
  await t.reply('U')
  await screen.findByLabelText('密码')
  expect(t.where()).toBe('/admin/sign-in?next=%2Fcalls%3Fresult%3Dunsaved')
  expect(t.calls).toHaveLength(1)
  expect(t.hits()).toBeLessThanOrEqual(1)
  expect(screen.queryByText('会话已过期，请重新登录')).toBeNull()
})

test('concurrent navigations share one probe, the sign-in page never probes, and going back to a page re-probes', async () => {
  const t = await app('/')
  void t.router.navigate({ to: '/accounts' })
  void t.router.navigate({ to: '/settings' })
  await tick()
  expect(t.calls).toHaveLength(1)
  await t.reply('U')
  await screen.findByLabelText('密码')
  expect(t.calls).toHaveLength(1)
  void t.router.navigate({ to: '/calls' })
  await t.reply('U')
  await waitFor(() => expect(t.where()).toContain('/admin/sign-in?next=%2Fcalls'))
  expect(t.calls).toHaveLength(2)
})

test('a failed first probe shows the banner; a retry that gets 401 is one initial redirect, no expiry notice', async () => {
  const t = await app('/')
  await t.reply('S')
  await screen.findByText('网关暂时不可用')
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await t.reply('U')
  await screen.findByLabelText('密码')
  expect(screen.queryByText('会话已过期，请重新登录')).toBeNull()
  expect(t.calls).toHaveLength(2)
})

test.each([
  ['unknown → 503 → retry 200', async (t: Awaited<ReturnType<typeof app>>) => { await t.reply('S'); fireEvent.click(await screen.findByRole('button', { name: '重试' })); await t.reply('ok') }],
  ['out → network error → retry 200', async (t: Awaited<ReturnType<typeof app>>) => { await t.reply('U'); void t.router.navigate({ to: '/' }); await t.reply('N'); fireEvent.click(await screen.findByRole('button', { name: '重试' })); await t.reply('ok') }],
])('after %s the session is confirmed, so an ordinary 401 then ends it completely', async (_name, reach) => {
  const t = await app('/')
  await reach(t)
  await screen.findByRole('button', { name: '退出登录' })
  t.accountAction.openCodexLogin({ body: { account: 'a' }, patch: null })
  await screen.findByRole('dialog')
  t.client.setQueryData(['x'], 1)
  const before = t.hits()
  const from = t.calls.length
  const req = t.http.routes.accounts().catch(() => null)
  await t.reply('U', '/admin/v1/accounts', from)
  await req
  const expiredNote = await screen.findByText('会话已过期，请重新登录')
  expect(expiredNote.closest('.note')?.className).not.toContain('note--info')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(t.client.getQueryCache().getAll()).toHaveLength(0)
  expect(t.where()).toContain('/admin/sign-in')
  expect(t.hits() - before).toBe(1)
})

test('a held session that was faulted ends fully on a retry 401', async () => {
  const t = await app('/')
  await login(t)
  age()
  void t.router.navigate({ to: '/calls' })
  await t.reply('S')
  fireEvent.click(await screen.findByRole('button', { name: '重试' }))
  await t.reply('U')
  await screen.findByText('会话已过期，请重新登录')
  expect(t.where()).toBe('/admin/sign-in?next=%2Fcalls')
})

test('simultaneous 401s from many ordinary requests end the session and navigate once, to where the first one happened', async () => {
  const t = await app('/accounts')
  await login(t)
  const before = t.hits()
  const reqs = [0, 1, 2].map(() => t.http.routes.counters().catch((e: unknown) => e))
  await tick()
  for (const c of t.calls.filter((x) => x.url === '/admin/v1/counters')) await t.deliver(c, 'U')
  await Promise.all(reqs)
  await screen.findByText('会话已过期，请重新登录')
  expect(t.where()).toBe('/admin/sign-in?next=%2Faccounts')
  expect(t.hits() - before).toBe(1)
  expect(t.client.getQueryCache().getAll()).toHaveLength(0)
})

test('a 401 from a proxy without a JSON body does not end the session', async () => {
  const t = await app('/')
  await login(t)
  const req = t.http.routes.counters().catch((e: unknown) => e)
  await t.reply('J', '/admin/v1/counters')
  expect(await req).toEqual({ code: 'http_401', status: 401 })
  expect(t.where()).toBe('/admin/')
})

test('the shell shows each probe failure in plain words, probes once per trigger, and recovers on retry', async () => {
  const cases: [Kind, string][] = [['N', '无法连接网关'], ['S', '网关暂时不可用'], ['F', '登录失败次数过多'], ['J', '网关暂时不可用']]
  for (const [kind, words] of cases) {
    const t = await app('/')
    await t.reply(kind)
    await screen.findByText(new RegExp(words))
    expect(t.probes()).toHaveLength(1)
    expect(t.reads()).toHaveLength(0)
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await t.reply('ok')
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
    expect(t.probes()).toHaveLength(2)
    t.readsAreSound()
    await act(async () => void (await t.router.navigate({ to: '/accounts' })))
    expect(t.where()).toBe('/admin/accounts')
    expect(t.probes()).toHaveLength(2)
    t.readsAreSound()
    cleanup()
    unmounts.splice(0).forEach((u) => u())
  }
})

test('cold-load capabilities 503 across protected routes shows neutral failed state rather than false ledger-off or no-permission copy, and Retry restores them', async () => {
  for (const route of ['/calls', '/accounts', '/projects', '/settings']) {
    const t = await app(route)
    await t.reply('S')
    await screen.findByText('网关暂时不可用')
    const text = document.querySelector('main')?.textContent ?? ''
    expect(text, `${route} cold 503`).not.toMatch(/未启用调用账本|无权查看|not enabled|do not have permission/i)
    expect(text, `${route} neutral failed`).toContain('读取失败')
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await t.reply('ok')
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
    expect(document.querySelectorAll('.rail__item').length).toBeGreaterThan(0)
    cleanup()
    unmounts.splice(0).forEach((u) => u())
  }
})

test('within the recheck interval pages and navigation send nothing; after it a navigation sends exactly one probe, and a 401 there ends the session', async () => {
  const t = await app('/')
  await login(t)
  for (const to of ['/accounts', '/settings', '/']) await act(async () => void (await t.router.navigate({ to })))
  await act(async () => void (await t.router.navigate({ to: '/accounts', search: { ev: 'ev-rate_limited-1797400000000-00000000000000000000000000000001' } })))
  expect(t.reads().some((c) => c.url.startsWith('/admin/v1/events/'))).toBe(true)
  expect(t.probes()).toHaveLength(1)
  t.readsAreSound()
  visibility('hidden')
  age()
  visibility('visible')
  void t.router.navigate({ to: '/calls' })
  await t.reply('U')
  await screen.findByText('会话已过期，请重新登录')
  expect(t.probes()).toHaveLength(2)
  t.readsAreSound()
  expect(t.where()).toBe('/admin/sign-in?next=%2Fcalls')
})

test('coming back to the tab after the interval probes once; a 401 sends the user to sign-in from where they were', async () => {
  const t = await app('/settings')
  await login(t)
  visibility('hidden')
  document.dispatchEvent(new Event('visibilitychange'))
  visibility('visible')
  document.dispatchEvent(new Event('visibilitychange'))
  await tick()
  expect(t.probes()).toHaveLength(1)
  t.readsAreSound()
  age()
  document.dispatchEvent(new Event('visibilitychange'))
  await t.reply('U')
  await screen.findByText('会话已过期，请重新登录')
  expect(t.where()).toBe('/admin/sign-in?next=%2Fsettings')
  expect(t.probes()).toHaveLength(2)
  document.dispatchEvent(new Event('visibilitychange'))
  await tick()
  expect(t.probes()).toHaveLength(2)
})

test('nothing is sent for 13 hours while the tab is hidden', async () => {
  const t = await app('/')
  await login(t)
  const sent = t.calls.length
  vi.useFakeTimers()
  visibility('hidden')
  await vi.advanceTimersByTimeAsync(13 * 3600 * 1000)
  expect(t.calls).toHaveLength(sent)
  expect(t.where()).toBe('/admin/')
  vi.useRealTimers()
})

test('a visible page keeps polling at its own pace for 13 hours and never probes, signs out or leaves', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const t = await app('/')
  await login(t)
  visibility('visible')
  t.auto.on = true
  for (const c of t.calls.filter((x) => !x.done && x.url in AUTO)) {
    c.done = true
    c.settle(new Response(JSON.stringify(AUTO[c.url]), { status: 200 }))
  }
  const before = (url: string) => t.calls.filter((c) => c.url === url).length
  const statusBefore = before('/admin/v1/status')
  await vi.advanceTimersByTimeAsync(13 * 3600 * 1000)
  const polled = before('/admin/v1/status') - statusBefore
  const expected = (13 * 3600 * 1000) / 15_000
  expect(polled).toBeGreaterThanOrEqual(expected - 3)
  expect(polled).toBeLessThanOrEqual(expected + 3)
  expect(t.probes()).toHaveLength(1)
  expect(t.calls.some((c) => SESSION_CALLS.has(c.url))).toBe(false)
  expect(t.where()).toBe('/admin/')
  t.readsAreSound()
  vi.useRealTimers()
}, 120_000)

test('sign-out: the button locks while the request runs, success lands on /sign-in with no notice, and going back probes again', async () => {
  const t = await app('/accounts')
  await login(t)
  const button = screen.getByRole('button', { name: '退出登录' })
  fireEvent.click(button)
  await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(true))
  fireEvent.click(button)
  const call = await t.take('/admin/v1/sign-out')
  expect(call.init.body).toBeUndefined()
  expect(t.calls.filter((c) => c.url === '/admin/v1/sign-out')).toHaveLength(1)
  await t.deliver(call, 'ok')
  await screen.findByLabelText('密码')
  expect(t.where()).toBe('/admin/sign-in')
  expect(screen.queryByText('会话已过期，请重新登录')).toBeNull()
  expect(t.client.getQueryCache().getAll()).toHaveLength(0)
  void t.router.navigate({ to: '/calls' })
  await t.reply('U')
  await waitFor(() => expect(t.where()).toContain('next=%2Fcalls'))
})

test('a failed sign-out stays on the page, says so, and a later ordinary 401 still ends the session once', async () => {
  const t = await app('/accounts')
  await login(t)
  fireEvent.click(screen.getByRole('button', { name: '退出登录' }))
  await t.reply('F', '/admin/v1/sign-out')
  await screen.findByText('退出没有完成，请稍后再试')
  expect(t.where()).toBe('/admin/accounts')
  const req = t.http.routes.counters().catch(() => null)
  await t.reply('U', '/admin/v1/counters')
  await req
  await screen.findByText('会话已过期，请重新登录')
  expect(t.where()).toBe('/admin/sign-in?next=%2Faccounts')
})

test.each([
  ['the retry button first', 'dom', false],
  ['a navigation first', 'nav', false],
  ['the retry button first, sign-out in between', 'dom', true],
  ['a navigation first, sign-out in between', 'nav', true],
] as const)('one 401 for a retry and a navigation is one history commit: %s', async (_name, first, signOutBetween) => {
  const t = await app('/')
  await login(t)
  age()
  void t.router.navigate({ to: '/calls' })
  await t.reply('S')
  await screen.findByRole('button', { name: '重试' })
  await tick()
  const before = t.hits()
  const retry = () => fireEvent.click(screen.getByRole('button', { name: '重试' }))
  const nav = () => void t.router.navigate({ to: '/accounts' })
  for (const step of first === 'dom' ? [retry, nav] : [nav, retry]) {
    step()
    await tick()
  }
  expect(t.calls.filter((c) => c.url === PROBE && !c.done)).toHaveLength(1)
  if (signOutBetween) {
    const pending = await t.take(PROBE)
    fireEvent.click(screen.getByRole('button', { name: '退出登录' }))
    await t.reply('ok', '/admin/v1/sign-out')
    await screen.findByLabelText('密码')
    await t.deliver(pending, 'U')
  } else await t.reply('U')
  await screen.findByLabelText('密码')
  await tick()
  expect(t.hits() - before).toBe(1)
  const landed = first === 'dom' ? '/admin/sign-in?next=%2Fcalls' : '/admin/sign-in?next=%2Faccounts'
  expect(t.where()).toBe(signOutBetween ? '/admin/sign-in' : landed)
})

test('an old probe that answers 401 after a fresh sign-in leaves the new session and the location alone', async () => {
  const t = await app('/')
  await login(t)
  age()
  void t.router.navigate({ to: '/calls' })
  await t.reply('S')
  fireEvent.click(await screen.findByRole('button', { name: '重试' }))
  const old = await t.take(PROBE)
  void t.router.navigate({ to: '/accounts' })
  await tick()
  const signIn = t.data.signIn({ username: 'root', password: 'fake-secret' })
  await t.reply('ok', '/admin/v1/sign-in')
  await t.reply('ok')
  await signIn
  t.client.setQueryData(['kept'], 1)
  const before = t.hits()
  await t.deliver(old, 'U')
  await waitFor(() => expect(t.where()).toBe('/admin/accounts'))
  expect(t.hits()).toBe(before)
  expect(t.client.getQueryData(['kept'])).toBe(1)
})

test('a late answer through a real query and a real action ends idle: no error, no data, no refetch, no retry, and a newer fetch of the same key completes', async () => {
  const t = await app('/')
  const state: { run?: () => Promise<unknown>; error?: string | null; pending?: boolean } = {}
  const minimal: AccountsAnswer = { snapshot_at: '2030-01-01T00:00:00Z', discovery_storage: 'memory', accounts: [] }
  t.backend.injectBackend({ ...t.http.backend, accounts: async () => (await t.http.routes.accounts(), minimal) })
  function Probe() {
    const q = t.data.useAccounts()
    const [run, s] = t.data.useAction(() => t.http.routes.deleteAccount({ account: 'a' }))
    Object.assign(state, { run, error: s.error, pending: s.pending })
    return <p>{`${q.status}:${q.fetchStatus}:${q.error ? 'error' : 'clean'}:${q.data === undefined ? 'nodata' : 'data'}`}</p>
  }
  render(<QueryClientProvider client={t.client}><Probe /></QueryClientProvider>)
  await t.reply('ok')
  await screen.findByRole('button', { name: '退出登录' })
  const invalidate = vi.spyOn(t.client, 'invalidateQueries')
  await act(async () => void state.run!())
  fireEvent.click(screen.getByRole('button', { name: '退出登录' }))
  const accounts = await t.take('/admin/v1/accounts')
  const del = await t.take('/admin/v1/accounts/delete')
  await t.deliver(accounts, 'ok')
  await t.deliver(del, 'ok')
  expect(screen.getByText('pending:idle:clean:nodata')).toBeTruthy()
  expect(state).toMatchObject({ error: null, pending: false })
  expect(invalidate).not.toHaveBeenCalled()
  expect(t.calls.filter((c) => c.url === '/admin/v1/accounts')).toHaveLength(1)
  await t.reply('F', '/admin/v1/sign-out')
  await act(async () => void t.client.refetchQueries({ queryKey: ['accounts'] }))
  await t.reply('ok', '/admin/v1/accounts')
  await screen.findByText('success:idle:clean:data')
  expect(t.calls.filter((c) => c.url === '/admin/v1/accounts')).toHaveLength(2)
}, 15000)

test('every page reads only after the probe, and only its declared routes', async () => {
  const t = await app('/')
  await login(t)
  const pages: [string, string][] = [['/', '/admin/v1/calls/stats'], ['/calls', '/admin/v1/calls'], ['/calls/refused', '/admin/v1/calls/stats'], ['/accounts', '/admin/v1/accounts'], ['/settings', '/admin/v1/config']]
  for (const [to, route] of pages) {
    await act(async () => void (await t.router.navigate({ to })))
    await waitFor(() => expect(t.reads().some((c) => c.url.split('?')[0] === route)).toBe(true))
    expect(t.probes()).toHaveLength(1)
    t.readsAreSound()
  }
})

test('the capabilities the check of the session read are kept in the query cache: nobody asks for them again', async () => {
  const t = await app('/accounts')
  const check = await t.take(PROBE)
  check.done = true
  await act(async () => check.settle(new Response(JSON.stringify(CAPS_BODY), { status: 200 })))
  await tick()
  expect(t.client.getQueryData(['capabilities', {}])).toEqual(CAPS_BODY)
  expect(t.probes()).toHaveLength(1)
  t.readsAreSound()
})

test.each(['ok', 'U', 'S'] as const)('a sign-in check overtaken by a sign-out ends silently through the real form: no result, no notice, no refresh, no error (%s)', async (kind) => {
  const t = await app('/sign-in')
  const key = await screen.findByLabelText('密码')
  const cancel = vi.spyOn(t.client, 'cancelQueries')
  const invalidate = vi.spyOn(t.client, 'invalidateQueries')
  fireEvent.change(screen.getByLabelText('用户名'), { target: { value: 'root' } })
  fireEvent.change(key, { target: { value: 'fake-secret' } })
  fireEvent.submit(key.closest('form')!)
  await t.reply('ok', '/admin/v1/sign-in')
  const check = await t.take(PROBE)
  const out = t.data.signOut()
  await t.reply('ok', '/admin/v1/sign-out')
  await out
  await t.deliver(check, kind)
  await tick()
  expect(cancel).not.toHaveBeenCalled()
  expect(invalidate).not.toHaveBeenCalled()
  expect(t.client.getQueryCache().getAll()).toEqual([])
  expect(screen.queryByRole('alert')).toBeNull()
  expect(t.data.sessionSnapshot()).toMatchObject({ phase: 'out', hasSession: false, expired: false })
  expect((screen.getByRole('button', { name: '登录' }) as HTMLButtonElement).disabled).toBe(false)
})

test('the expiry notice does not come back when the sign-in page is visited again after leaving it', async () => {
  const t = await app('/')
  await login(t)
  age()
  void t.router.navigate({ to: '/calls' })
  await t.reply('U')
  await screen.findByText('会话已过期，请重新登录')
  void t.router.navigate({ to: '/accounts' })
  await t.reply('S')
  await screen.findByText('网关暂时不可用')
  void t.router.navigate({ to: '/sign-in' })
  await screen.findByLabelText('密码')
  expect(screen.queryByText('会话已过期，请重新登录')).toBeNull()
})

test('cleaning up an older installer leaves the current one working', async () => {
  const t = await app('/')
  await login(t)
  const current = new QueryClient()
  unmounts.push(t.guard.installSessionGuard(t.router, current))
  unmounts.shift()?.()
  current.setQueryData(['kept'], 1)
  const from = t.calls.length
  const request = t.http.routes.accounts().catch(() => undefined)
  await t.reply('U', '/admin/v1/accounts', from)
  await request
  await waitFor(() => expect(t.where()).toBe('/admin/sign-in?next=%2F'))
  expect(current.getQueryData(['kept'])).toBeUndefined()
})

test('after the only installer is cleaned up a session end does nothing to the page', async () => {
  const t = await app('/')
  await login(t)
  unmounts.shift()?.()
  const from = t.calls.length
  const request = t.http.routes.accounts().catch(() => undefined)
  await t.reply('U', '/admin/v1/accounts', from)
  await request
  expect(t.data.sessionSnapshot().phase).toBe('out')
  expect(t.where()).toBe('/admin/')
})

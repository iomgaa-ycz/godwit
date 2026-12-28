import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { ReactNode } from 'react'
import { router } from '../app/router'
import { CodexLoginDialog } from '../components/data/CodexLogin'
import type { LoginInit } from '../components/data/CodexLogin'
import { TooltipProvider } from '../components/ui/tooltip'
import { injectBackend, type Backend } from './backend'
import type { CodexStartBody, UpdateAccountBody } from './contract'
import { backend as fake } from './fake'
import { callAnswer } from '../mock/contract/calls'
import { backend as http, routes } from './http'
import { clearCooldown, ensureSession, errorCode, sessionSnapshot, shouldRefetchOnFocus, shouldRetryQuery, signIn, signOut, updateAccount, useAccount, useAccounts, useAction, useCallDetail, useHomeData, useStatus, useWrite } from './index'
import { countBuckets } from './views/accounts'

const wrap = (children: ReactNode) => <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{children}</QueryClientProvider>
/** An observer outside the router has no navigation to take the session to `in`; do what the router's check does, against the injected backend. */
async function enterSession(): Promise<void> {
  expect((await ensureSession('/')).kind).toBe('pass')
  expect(sessionSnapshot().phase).toBe('in')
}
function Accounts() {
  const { data, isError } = useAccounts()
  if (data) {
    const counts = countBuckets(data.accounts)
    return <p>{`accounts:${counts.normal + counts.resting + counts.attention}`}</p>
  }
  return <p>{isError ? 'error' : 'loading'}</p>
}
/** A call read by its identity; the failure's code is what the page shows. */
function CallProbe() {
  const { data, isError, error } = useCallDetail('100001', undefined)
  if (data) return <p>call:ok</p>
  return <p>{isError ? `failed:${String((error as { code?: string }).code)}` : 'loading'}</p>
}
function AccountModels({ id }: { id: string }) {
  const { data } = useAccount(id)
  return <p>{data ? `models:${data.models.join(',')}` : 'loading'}</p>
}
const accountOf = (body: UpdateAccountBody): string => body.account
function ModelsWrite({ account }: { account: string }) {
  const [run] = useWrite('update', accountOf, updateAccount)
  return (
    <>
      <button type="button" onClick={() => void run({ account, patch: { models: ['smoke-updated-model'] } })}>set</button>
      <button type="button" onClick={() => void run({ account, patch: { models: null } })}>unset</button>
    </>
  )
}
function Cooldown({ account }: { account: string }) {
  const [run, state] = useAction(clearCooldown)
  return <button type="button" onClick={() => void run(account)}>{state.result ? `cleared:${String(state.result.cleared.account_cooldown)}` : state.error ? `error:${state.error}` : 'idle'}</button>
}
function SignInProbe() {
  const [run, state] = useAction(signIn)
  return <button type="button" onClick={() => void run({ username: 'root', password: 'test-key' })}>{state.error ?? 'idle'}</button>
}
afterEach(() => { cleanup(); injectBackend(null); vi.unstubAllGlobals() })
test('the account query and write hook run against development and HTTP fetch double', async () => {
  injectBackend(fake)
  await enterSession()
  render(wrap(<><Accounts /><Cooldown account="glm-spare" /></>))
  await waitFor(() => expect(screen.getByText(/^accounts:\d+$/)).toBeTruthy())
  screen.getByRole('button').click()
  await waitFor(() => expect(screen.getByText(/^cleared:(true|false)$/)).toBeTruthy())
  cleanup()
  injectBackend(http)
  const calls: { url: string; body: string | null }[] = []
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    calls.push({ url, body: typeof init?.body === 'string' ? init.body : null })
    const body = { account: 'a', cleared: { account_cooldown: true, model_cooldowns: 0 }, remaining: { credential_locked: false, breaker: 'closed', breaker_open_until: null } }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
  })
  render(wrap(<Cooldown account="a" />))
  screen.getByRole('button').click()
  await waitFor(() => expect(screen.getByText('cleared:true')).toBeTruthy())
  expect(calls).toEqual([{ url: '/admin/v1/accounts/clear-cooldown', body: '{"account":"a"}' }])
})
test('sign-in as a real request, the sign-in form smoke render, and contract read projections', async () => {
  injectBackend(http)
  render(wrap(<SignInProbe />))
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'm' } }), { status: 401 }))
  screen.getByRole('button').click()
  await waitFor(() => expect(screen.getByText('unauthorized')).toBeTruthy())
  cleanup()
  router.update({ history: createMemoryHistory({ initialEntries: ['/admin/sign-in'] }) })
  render(wrap(<TooltipProvider><RouterProvider router={router} /></TooltipProvider>))
  await waitFor(() => expect(screen.getByLabelText('密码')).toBeTruthy())
  expect(screen.getByRole('button', { name: '登录' })).toBeTruthy()
  const sample = (await fake.accounts()).accounts[0]
  let empty = false
  vi.stubGlobal('fetch', async (url: string) => {
    const body = url === '/admin/v1/accounts'
      ? { accounts: empty ? [] : [{ ...sample, id: 'a1' }], discovery_storage: 'file', snapshot_at: '2026-01-01T00:00:00.000000000Z' }
      : url === '/admin/v1/counters' ? { counters: empty ? [] : [{ slot: 's', plugin: 'p', event: 'e', count: 3 }] }
        : { presets: empty ? [] : [{ id: 'openai', adapter: 'openai-compat', description: 'OpenAI', settings: {} }] }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
  })
  const accounts = await routes.accounts()
  expect(accounts.accounts.map((a) => a.id)).toEqual(['a1'])
  expect(accounts.accounts[0]).toMatchObject({ adapter: sample.adapter, breaker: sample.breaker, admission: sample.admission })
  expect(accounts.discovery_storage).toBe('file')
  const counters = await routes.counters()
  expect(counters.counters).toEqual([{ slot: 's', plugin: 'p', event: 'e', count: 3 }])
  const presets = await routes.presets()
  expect(presets.presets).toEqual([{ id: 'openai', adapter: 'openai-compat', description: 'OpenAI', settings: {} }])
  empty = true
  expect((await routes.accounts()).accounts).toEqual([])
  expect((await routes.counters()).counters).toEqual([])
  expect((await routes.presets()).presets).toEqual([])
})
test('before the session is in a page shows no data and asks for none, and the probe goes before any data read', async () => {
  injectBackend(http)
  const urls: string[] = []
  vi.stubGlobal('fetch', async (url: string) => {
    urls.push(url)
    const body = url.endsWith('/capabilities') ? { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] } : url.endsWith('/presets') ? { presets: [] } : url.includes('/calls/') ? callAnswer('100001') : { result: 'signed_out' }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } })
  })
  await signOut()
  urls.length = 0
  render(wrap(<CallProbe />))
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.getByText('loading')).toBeTruthy()
  expect(urls).toEqual([])
  await enterSession()
  await waitFor(() => expect(screen.getByText('call:ok')).toBeTruthy())
  expect(urls[0]).toBe('/admin/v1/capabilities')
  expect(urls.slice(1)).toEqual([expect.stringMatching(/^\/admin\/v1\/calls\/100001/)])
})
test('typing a call id in the search looks the call up and shows the controlled state when the gateway does not know it', async () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  injectBackend({ ...fake, call: async () => { throw { code: 'call_not_found', status: 404 } } })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider delayDuration={300}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await router.navigate({ to: '/' })
  const trigger = await screen.findByRole('button', { name: '搜索项目、账号、key 或调用 ID' })
  trigger.click()
  const input = (await screen.findByRole('combobox')) as HTMLInputElement
  fireEvent.change(input, { target: { value: '1234567890123' } })
  await waitFor(() => expect(input.value).toBe('1234567890123'))
  await waitFor(() => expect(within(screen.getByRole('dialog')).getByText(/没找到这次调用/)).toBeTruthy())
})
test('a call the gateway does not know answers once: the production defaults do not retry it or refetch it on focus', async () => {
  let calls = 0
  injectBackend({ ...fake, call: async () => { calls++; throw { code: 'call_not_found', status: 404 } } })
  await enterSession()
  const client = new QueryClient({ defaultOptions: { queries: { retry: shouldRetryQuery, refetchOnWindowFocus: shouldRefetchOnFocus } } })
  render(<QueryClientProvider client={client}><CallProbe /></QueryClientProvider>)
  await waitFor(() => expect(screen.getByText('failed:call_not_found')).toBeTruthy())
  expect(calls).toBe(1)
})
test('Codex login of a new account sends its models once, writes through the hook invalidate queries, and the default loader picks fake', async () => {
  const starts: CodexStartBody[] = []
  injectBackend({ ...fake, startCodexLogin: async (body) => { starts.push(body); return fake.startCodexLogin(body) } })
  await enterSession()
  const init: LoginInit = { body: { account: 'codex-new', models: ['gpt-5.5-codex'] }, patch: null }
  render(wrap(<TooltipProvider><CodexLoginDialog init={init} onClose={() => {}} /></TooltipProvider>))
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(starts.length).toBe(1))
  expect(starts[0].account).toBe('codex-new')
  expect(starts[0].models?.length).toBeGreaterThan(0)
  cleanup()
  let models: string[] | null = null
  injectBackend({
    ...fake,
    account: async (id, options) => {
      const detail = await fake.account(id, options)
      return models ? { ...detail, models } : detail
    },
    updateAccount: async (body) => {
      if ('models' in body.patch) models = Array.isArray(body.patch.models) ? (body.patch.models as string[]) : null
      return fake.updateAccount(body)
    },
  })
  await enterSession()
  render(wrap(<><AccountModels id="glm-main" /><ModelsWrite account="glm-main" /></>))
  await waitFor(() => expect(screen.getByText(/^models:/)).toBeTruthy())
  const before = screen.getByText(/^models:/).textContent!
  fireEvent.click(screen.getByRole('button', { name: 'set' }))
  await waitFor(() => expect(screen.getByText('models:smoke-updated-model')).toBeTruthy())
  fireEvent.click(screen.getByRole('button', { name: 'unset' }))
  await waitFor(() => expect(screen.getByText(before)).toBeTruthy())
  injectBackend(null)
  const { loadBackend } = await import('./backend')
  const loaded: Backend = await loadBackend()
  expect(loaded).toBe(fake)
  expect(loaded).not.toBe(http)
})
test('retrying the login dialog starts again after a failed start and never restarts a login that began', async () => {
  let attempts = 0
  let statusReads = 0
  const started: CodexStartBody[] = []
  injectBackend({
    ...fake,
    startCodexLogin: async (body) => {
      attempts++
      if (attempts === 1) throw { code: 'network_error', status: 0 }
      started.push(body)
      return fake.startCodexLogin(body)
    },
    codexLoginStatus: async (body) => {
      statusReads++
      return fake.codexLoginStatus(body)
    },
  })
  await enterSession()
  render(wrap(<TooltipProvider><CodexLoginDialog init={{ body: { account: 'codex-new', models: ['gpt-5.5-codex'] }, patch: null }} onClose={() => {}} /></TooltipProvider>))
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(screen.getByText('没有收到网关的完整回答，登录是否已开始不确定')).toBeTruthy())
  expect(started.length).toBe(0)
  expect(attempts).toBe(1)
  expect(statusReads).toBe(0)
  fireEvent.click(screen.getByRole('button', { name: '开始登录' }))
  await waitFor(() => expect(started.length).toBe(1))
  expect(attempts).toBe(2)
  await waitFor(() => expect(screen.getByText('ABCD-1234')).toBeTruthy())
  expect(screen.queryByRole('button', { name: '开始登录' })).toBeNull()
  expect(started.length).toBe(1)
})
test('a rejection that carries no code reports the generic error code', () => {
  for (const value of ['boom', null, undefined, 42, { code: 7 }]) expect(errorCode(value)).toBe('error')
  expect(errorCode({ code: 'account_not_found' })).toBe('account_not_found')
})
test('the 24-hour window asks calls/stats for the last 24 hours', async () => {
  const asked: unknown[] = []
  injectBackend({ ...fake, callsStats: async (query) => { asked.push(query); return fake.callsStats(query) } })
  await enterSession()
  function Probe() {
    const home = useHomeData({ period: '24h' })
    return <p>{home.projects.data ? 'stats:ok' : 'loading'}</p>
  }
  render(wrap(<Probe />))
  await waitFor(() => expect(screen.getByText('stats:ok')).toBeTruthy())
  expect(asked.length).toBeGreaterThan(0)
  for (const query of asked) expect(query).toMatchObject({ period: 'last:24h' })
})
test('a backend chunk that failed to load is not cached in this module: the next load retries', async () => {
  vi.resetModules()
  let attempts = 0
  vi.doMock('./fake', () => {
    attempts++
    if (attempts === 1) throw new Error('chunk load failed')
    return { backend: fake }
  })
  try {
    const { loadBackend } = await import('./backend')
    await expect(loadBackend()).rejects.toThrow()
    await expect(loadBackend()).resolves.toBe(fake)
    expect(attempts).toBe(2)
  } finally {
    vi.doUnmock('./fake')
    vi.resetModules()
  }
})
test('the accounts page keeps its table when the status and presets answers fail', async () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  let statusReads = 0
  let presetReads = 0
  injectBackend({
    ...fake,
    status: async () => { statusReads++; throw { code: 'network_error', status: 0 } },
    presets: async () => { presetReads++; throw { code: 'network_error', status: 0 } },
  })
  router.update({ history: createMemoryHistory({ initialEntries: ['/admin/accounts'] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider delayDuration={300}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await router.navigate({ to: '/accounts' })
  await waitFor(() => expect(document.querySelector('table')).toBeTruthy(), { timeout: 4000 })
  await waitFor(() => expect(statusReads > 0 && presetReads > 0).toBe(true), { timeout: 4000 })
  expect(document.querySelector('.acct-mstrip')).toBeTruthy()
  const presetNames = [...document.querySelectorAll('.acct-row__preset')].map((n) => n.textContent)
  expect(presetNames).toContain('DeepSeek')
  expect(presetNames).not.toContain('deepseek')
}, 20000)
function PoolProbe() {
  const query = useStatus({ every: 100 })
  return <p>{query.data ? 'pool:ok' : 'loading'}</p>
}
test('the status query keeps its previous answer while a new tick is in flight', async () => {
  let reads = 0
  injectBackend({
    ...fake,
    status: async () => {
      if (reads++ > 0) await new Promise((resolve) => setTimeout(resolve, 60))
      return fake.status()
    },
  })
  await enterSession()
  render(wrap(<PoolProbe />))
  await waitFor(() => expect(screen.getByText('pool:ok')).toBeTruthy())
  const seen: string[] = []
  for (let index = 0; index < 15; index++) {
    await new Promise((resolve) => setTimeout(resolve, 20))
    seen.push(document.body.textContent ?? '')
  }
  expect(reads).toBeGreaterThan(1)
  expect(seen.some((text) => text.includes('loading'))).toBe(false)
}, 20000)

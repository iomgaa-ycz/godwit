import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import type { AccountDetailView, AccountRow, StatsGroup } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { refreshKeys } from '../../data/refresh'
import { createWorld } from '../../mock/contract/world'

const world = createWorld()
const base: AccountDetailView = await world.account('glm-main')
const metrics = (await world.callsStats({ dimension: 'account' })).total
const LATER = '2026-12-17T10:00:00Z'
const UNKNOWN = /网关没有确认是否已生效/
const fail = (code: string, status: number) => ({ code, status })
const cooling = (id: string, o: Partial<AccountDetailView> = {}): AccountDetailView => ({
  ...base, id, models: ['glm-5.3'], preset: null, quota: null, state: 'cooling', state_reason: 'rate_limit', recovers_at: LATER, needs_person: false, credential_locked: false, can_restore_quota: false,
  file: { adapter: 'openai-compat' }, file_status: 'current', ...o,
})
const seen: Record<string, unknown[]> = {}
const count = (name: string): number => (seen[name] ?? []).length
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T

let client: QueryClient
let shown = false
async function mount(path: string, over: Partial<AdminApi> = {}) {
  injectBackend({ ...fake, ...spy({ ...world, account: async (id: string) => cooling(id), ...over }), probeSession: fake.probeSession, confirmSession: fake.confirmSession })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={client}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
}
const go = (to: string) => act(() => router.navigate({ to: to as '/' }))
beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  injectBackend(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
  for (const k of Object.keys(seen)) delete seen[k]
})

const button = (name: string) => screen.findByRole('button', { name })
/** A write that stays pending until `settle` and then ends in an unknown result. */
const lost = () => {
  let settle = () => {}
  const clearCooldown: AdminApi['clearCooldown'] = () => new Promise((_, no) => (settle = () => no(fail('network_error', 0))))
  return { clearCooldown, settle: () => act(async () => settle()) }
}

test('a pending write and its result stay with the account they were for when the page moves to another account', async () => {
  const w = lost()
  await mount('/accounts/acct-b', { clearCooldown: w.clearCooldown })
  await button('解除冷却')
  await go('/accounts/acct-a')
  await screen.findAllByText('acct-a')
  fireEvent.click(await button('解除冷却'))
  await waitFor(() => expect(count('clearCooldown')).toBe(1))
  await go('/accounts/acct-b')
  await w.settle()
  expect(screen.queryByText(UNKNOWN)).toBeNull()
  expect((await button('解除冷却')).hasAttribute('disabled')).toBe(false)
})

const unknownAfterClear = async (over: Partial<AdminApi>) => {
  const w = lost()
  await mount('/accounts/acct-a', { clearCooldown: w.clearCooldown, ...over })
  fireEvent.click(await button('解除冷却'))
  await waitFor(() => expect(count('clearCooldown')).toBe(1))
  await w.settle()
  await screen.findByText(UNKNOWN)
}

test('a check that could not read leaves the unknown result standing and says so; the write button waits for the check', async () => {
  let reads = 0
  let release = () => {}
  await unknownAfterClear({
    account: async (id: string) => {
      if (++reads === 1) return cooling(id)
      await new Promise<void>((go) => (release = go))
      throw fail('internal_error', 500)
    },
  })
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(reads).toBe(2))
  expect(screen.getByRole('button', { name: '核对' }).hasAttribute('disabled')).toBe(true)
  expect(screen.getByRole('button', { name: '解除冷却' }).hasAttribute('disabled')).toBe(true)
  await act(async () => release())
  await screen.findByText(/核对没有读到结果/)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
  expect(screen.getByRole('button', { name: '核对' }).hasAttribute('disabled')).toBe(false)
  expect(count('clearCooldown')).toBe(1)
})

test('a check that read ends the unknown result', async () => {
  await unknownAfterClear({})
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(screen.queryByText(UNKNOWN)).toBeNull())
  expect(count('clearCooldown')).toBe(1)
})

const refreshed = async (over: Partial<AdminApi>) => {
  const refreshModels: AdminApi['refreshModels'] = async () => {
    throw fail('network_error', 0)
  }
  await mount('/accounts/acct-a', { refreshModels, account: async (id: string) => cooling(id, { discovery: base.discovery }), ...over })
  fireEvent.click(await button('刷新模型'))
  await screen.findByText(UNKNOWN)
}

test('a manual model refresh that ended unknown offers the read-only check, never a second write by itself', async () => {
  await refreshed({})
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(screen.queryByText(UNKNOWN)).toBeNull())
  expect(count('refreshModels')).toBe(1)
})

test('a model refresh check ends the unknown result while the ledger is off: the events of the band take no part', async () => {
  await refreshed({ events: async () => Promise.reject(fail('ledger_unavailable', 503)) })
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(screen.queryByText(UNKNOWN)).toBeNull())
  expect(screen.queryByText(/核对没有读到结果/)).toBeNull()
})

test('a model refresh check that could not read keeps the unknown result', async () => {
  let reads = 0
  await refreshed({ account: async (id: string) => (++reads === 1 ? cooling(id, { discovery: base.discovery }) : Promise.reject(fail('internal_error', 500))) })
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await screen.findByText(/核对没有读到结果/)
  expect(screen.getByText(UNKNOWN)).toBeTruthy()
})

// ---------------------------------------------------------------------------
// The account page's blocks when the ledger cannot answer

const row = (id: string, o: Partial<AccountRow> = {}): AccountRow => ({ ...cooling(id), ...o })
const read = (answer: (q: Parameters<AdminApi['events']>[0]) => Promise<unknown>): Partial<AdminApi> => ({ events: ((q) => answer(q)) as AdminApi['events'] })
const listPage = (over: Partial<AdminApi> = {}) => mount('/accounts', { accounts: async () => ({ ...(await world.accounts()), accounts: [row('acct-a')] }), ...over })

test.each([
  ['ledger_unavailable', '调用账本没有启用或配置有误，修正 ledger 插件配置后重新加载', true],
  ['ledger_not_ready', '调用账本正在启动扫描，稍后自动刷新', false],
  ['ledger_failed', '读取调用账本出错，详情见网关日志', true],
] as const)('the account list says why the ledger cannot answer (%s) and offers a retry where one helps', async (code, words, retry) => {
  await listPage(read(() => Promise.reject(fail(code, 503))))
  expect((await screen.findByText(words)).closest('.acct-table')).not.toBeNull()
  expect(screen.queryAllByRole('button', { name: '重试' })).toHaveLength(retry ? 1 : 0)
  expect(screen.getAllByText('状态读不到').length).toBeGreaterThan(0)
})

test('the retry reads the ledger again and the account list draws the day once it answers', async () => {
  let ledger = false
  await listPage(read(async (q) => (ledger ? world.events(q) : Promise.reject(fail('ledger_failed', 503)))))
  await screen.findByText('读取调用账本出错，详情见网关日志')
  ledger = true
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(screen.queryByText('读取调用账本出错，详情见网关日志')).toBeNull())
  expect([count('events'), count('callsStats')]).toEqual([2, 3])
})

test('a ledger that answers neither the events nor the calls is one line with one retry, which reads both again', async () => {
  let ledger = false
  const answer = <T,>(give: () => Promise<T>) => (ledger ? give() : Promise.reject(fail('ledger_failed', 503)))
  await listPage({ events: (q) => answer(() => world.events(q)), callsStats: (q) => answer(() => world.callsStats(q)) })
  await waitFor(() => expect(count('callsStats')).toBe(2))
  expect(await screen.findAllByText('读取调用账本出错，详情见网关日志')).toHaveLength(1)
  ledger = true
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(screen.queryByText('读取调用账本出错，详情见网关日志')).toBeNull())
  expect([count('events'), count('callsStats')]).toEqual([2, 5])
  expect(screen.getByRole('img', { name: 'acct-a 过去 24 小时没有调用，也没有冷却、熔断或锁定' })).toBeTruthy()
})

test('a read that fails after data was shown keeps the data and still says so', async () => {
  let ledger = true
  await listPage(read(async (q) => (ledger ? world.events(q) : Promise.reject(fail('ledger_failed', 503)))))
  await screen.findByRole('img', { name: /过去 24 小时没有调用/ })
  ledger = false
  await act(() => refreshKeys(client, [['events']]))
  await screen.findByText('读取调用账本出错，详情见网关日志')
  expect(screen.getByRole('img', { name: /过去 24 小时没有调用/ })).toBeTruthy()
})

test('a failed project row on the detail page says why and offers a retry', async () => {
  const group = (key: string): StatsGroup => ({ ...metrics, key, buckets: [], calls: 5 })
  let ledger = false
  await mount('/accounts/acct-a', {
    callsStats: (async (q) => {
      const answer = await world.callsStats(q)
      if (q.dimension === 'project') return { ...answer, groups: [group('alpha')] }
      if (q.project === undefined) return { ...answer, groups: [{ ...group('acct-a'), buckets: [] }] }
      return ledger ? { ...answer, groups: [{ ...group('acct-a'), attempts: 3, failed_attempts: 1 }] } : Promise.reject(fail('ledger_failed', 503))
    }) as AdminApi['callsStats'],
  })
  await screen.findByText('读取调用账本出错，详情见网关日志')
  ledger = true
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(screen.queryByText('读取调用账本出错，详情见网关日志')).toBeNull())
})

test('the 24-hour block of the detail page keeps its data when a later read fails, and says so', async () => {
  let ledger = true
  await mount('/accounts/glm-main', {
    callsStats: (async (q) => {
      const answer = await world.callsStats(q)
      if (q.dimension !== 'account' || q.project !== undefined) return { ...answer, groups: [] }
      return ledger ? answer : Promise.reject(fail('ledger_failed', 503))
    }) as AdminApi['callsStats'],
  })
  await screen.findByRole('group', { name: /24 小时调用/ })
  ledger = false
  await act(() => refreshKeys(client, [['calls_stats']]))
  await screen.findByText('读取调用账本出错，详情见网关日志')
  expect(screen.getByRole('group', { name: /24 小时调用/ })).toBeTruthy()
})

test('the status band of the detail page keeps its spans when a later read fails, says so, and its retry reads again', async () => {
  let ledger = true
  await mount('/accounts/deepseek-b', read(async (q) => (ledger ? world.events(q) : Promise.reject(fail('ledger_failed', 503)))))
  const band = () => screen.getByRole('button', { name: 'deepseek-b 过去 24 小时：40 个调用、熔断 1 段' })
  await waitFor(() => expect(band()).toBeTruthy())
  ledger = false
  await act(() => refreshKeys(client, [['events']]))
  await screen.findByText('读取调用账本出错，详情见网关日志')
  expect(band()).toBeTruthy()
  expect(band().closest('.obars__track')).not.toBeNull()
  expect(document.querySelector('.obars + .empty-line')?.textContent).toContain('读取调用账本出错')
  ledger = true
  fireEvent.click(screen.getByRole('button', { name: '重试' }))
  await waitFor(() => expect(screen.queryByText('读取调用账本出错，详情见网关日志')).toBeNull())
  expect(count('events')).toBe(3)
})

test('a 400 on a read names the route and the code in a development build', async () => {
  await listPage(read(() => Promise.reject(fail('bad_request', 400))))
  await screen.findByText('请求没被网关接受')
  expect(document.body.textContent).toContain('events · bad_request · 400')
})

// ---------------------------------------------------------------------------
// The pool picture

test('an account that rests with calls still in flight shows its inline in-flight count in the table', async () => {
  await listPage({ accounts: async () => ({ ...(await world.accounts()), accounts: [row('acct-a', { callable: false, admission: { active: 2, queued: 0 } }), row('acct-b', { callable: false, admission: { active: 0, queued: 0 } })] }) })
  const rowOf = (id: string) => [...document.querySelectorAll('tbody tr:not(.tgroup__head)')].find((r) => r.querySelector('td.table__primary .mono')?.textContent === id) as HTMLElement
  await waitFor(() => expect(rowOf('acct-a')).toBeTruthy())
  expect(rowOf('acct-a').querySelector('.acct-slots__num')?.textContent).toMatch(/^2 \/ /)
  expect(rowOf('acct-b').querySelector('.acct-slots__num')?.textContent).toMatch(/^0 \/ /)
})

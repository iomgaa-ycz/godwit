import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'
import { TooltipProvider } from '../ui/tooltip'
import { navKeyOf } from './nav'

const first = createWorld()
const [one] = (await first.accounts()).accounts
const config = await first.config()
const detail = await first.account('glm-main')
const seen: Record<string, unknown[]> = {}
const asked = (name: string): unknown[] => seen[name] ?? []
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T
let shown = false
async function mount(path: string, over: Partial<AdminApi> = {}) {
  injectBackend({ ...fake, ...spy({ ...createWorld(), account: async (id: string) => ({ ...detail, id }), ...over }), probeSession: fake.probeSession, confirmSession: fake.confirmSession })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
}
const leave = async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  for (const k of Object.keys(seen)) delete seen[k]
}

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  await leave()
  injectBackend(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const nav = () => screen.getByRole('navigation', { name: '主导航' })
const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
const withNeeds = async (needs: string[]) => ({ ...(await first.status()), accounts: { total: 9, callable: 9, needs_person: needs } })

test('the red count is the number of accounts that need a person in the status, read every 15 seconds; zero shows no count', async () => {
  let needs = ['a', 'b', 'c']
  await mount('/accounts/z-1', {
    status: () => withNeeds(needs),
    accounts: async () => ({ ...(await first.accounts()), accounts: [{ ...one, needs_person: true }] }),
  })
  const badge = await within(nav()).findByLabelText('3 个账号要你处理')
  expect([badge.textContent, badge.className]).toEqual(['3', expect.stringContaining('red')])
  needs = []
  await advance(14_000)
  expect(asked('status')).toHaveLength(1)
  expect(within(nav()).getByLabelText('3 个账号要你处理')).toBeTruthy()
  await advance(1_500)
  await waitFor(() => expect(asked('status')).toHaveLength(2))
  await waitFor(() => expect(within(nav()).queryByLabelText(/个账号要你处理/)).toBeNull())
})

test('the left rail links every page, and the wordmark goes home', async () => {
  await mount('/accounts/z-1')
  await screen.findByText('预设与适配器', { selector: 'dt' })
  const links = within(nav()).getAllByRole('link')
  expect(links.map((a) => [a.querySelector('.rail__text')?.textContent, a.getAttribute('href')])).toEqual([
    ['概览', '/admin/'],
    ['调用记录', '/admin/calls'],
    ['模型与账号', '/admin/accounts'],
    ['项目', '/admin/projects'],
    ['设置', '/admin/settings'],
  ])
  const mark = document.querySelector('.wordmark') as HTMLElement
  expect([mark.tagName, mark.getAttribute('href')]).toEqual(['A', '/admin/'])
  fireEvent.click(within(nav()).getByText('调用记录'))
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls'))
})

/** How often each route was asked since the page opened. */
const counts = (): Record<string, number> => Object.fromEntries(Object.entries(seen).map(([route, asks]) => [route, asks.length]))
/** What was asked beyond an earlier count. */
const beyond = (before: Record<string, number>): Record<string, number> => Object.fromEntries(Object.entries(counts()).flatMap(([route, n]) => (n > (before[route] ?? 0) ? [[route, n - (before[route] ?? 0)]] : [])))
const drawn = () => waitFor(() => expect(document.querySelector('main')?.textContent).not.toContain('正在读取'))
const item = (name: string) => within(nav()).getByRole('link', { name: new RegExp(`^${name}`) })
/** Opened from the settings, which leave a fresh status and configuration behind. The choices of the filters of the calls page are read after its list, never ahead. */
const AHEAD: [string, string, Record<string, number>, Record<string, number>][] = [
  ['概览', '/', { callsStats: 2, events: 1, accounts: 1, presets: 1 }, {}],
  ['项目', '/projects', { callsStats: 1 }, {}],
  ['调用记录', '/calls', { calls: 2, callsStats: 2 }, { accounts: 1, callsStats: 1 }],
  ['模型与账号', '/accounts', { accounts: 1, events: 1, callsStats: 2, presets: 1 }, { callsStats: 1 }],
]

test.each(AHEAD)('a pointer that rests on %s asks for what its page opens with, once, and the press finds it there', async (name, path, ahead, later) => {
  await mount('/settings')
  await drawn()
  await advance(100)
  const start = counts()
  fireEvent.mouseEnter(item(name))
  expect(beyond(start)).toEqual({})
  await advance(60)
  expect(beyond(start)).toEqual(ahead)
  expect(router.state.location.pathname).toBe('/settings')
  const before = counts()
  fireEvent.click(item(name))
  await waitFor(() => expect(router.state.location.pathname).toBe(path))
  await drawn()
  await advance(100)
  expect(beyond(before)).toEqual(later)
})

test('an answer that still stands is not asked for again ahead of its page, one that is old is', async () => {
  await mount('/')
  await drawn()
  expect(asked('config')).toHaveLength(1)
  fireEvent.mouseEnter(item('设置'))
  await advance(60)
  expect(asked('config')).toHaveLength(1)
  fireEvent.mouseLeave(item('设置'))
  const now = Date.now
  const later = vi.spyOn(Date, 'now').mockImplementation(() => now() + 61_000)
  try {
    fireEvent.mouseEnter(item('设置'))
    await advance(60)
    expect(asked('config')).toHaveLength(2)
    fireEvent.click(item('设置'))
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
    await drawn()
    expect(asked('config')).toHaveLength(2)
  } finally {
    later.mockRestore()
  }
})

test('a pointer that only crosses an item asks for nothing, nor does the item of the page on screen; the focus rests like a pointer, and a finger asks at once', async () => {
  await mount('/settings')
  await drawn()
  await advance(100)
  const start = counts()
  for (const name of ['概览', '项目', '调用记录', '模型与账号']) {
    fireEvent.mouseEnter(item(name))
    fireEvent.mouseLeave(item(name))
    fireEvent.focus(item(name))
    fireEvent.blur(item(name))
  }
  fireEvent.mouseEnter(item('设置'))
  fireEvent.focus(item('设置'))
  fireEvent.touchStart(item('设置'))
  await advance(200)
  expect(beyond(start)).toEqual({})
  fireEvent.focus(item('调用记录'))
  await advance(60)
  expect(beyond(start)).toEqual({ calls: 2, callsStats: 2 })
  const before = counts()
  fireEvent.touchStart(item('模型与账号'))
  await advance(0)
  expect(beyond(before)).toEqual({ accounts: 1, events: 1, callsStats: 2, presets: 1 })
})

test('a read ahead that fails is told to nobody: the page asks again and says why', async () => {
  let reads = 0
  await mount('/settings', { accounts: () => (reads++, Promise.reject({ code: 'admin_unavailable', status: 503 })) })
  await drawn()
  fireEvent.mouseEnter(item('模型与账号'))
  await advance(60)
  expect(reads).toBe(1)
  expect(document.querySelector('main')?.textContent).not.toContain('网关暂时不可用')
  fireEvent.click(item('模型与账号'))
  await waitFor(() => expect(document.querySelector('main')?.textContent).toContain('网关暂时不可用'))
  expect(reads).toBe(2)
})

test('a page lights the item it is read from: overview on /, projects under /projects, calls and refused under /calls', async () => {
  const want = { '/': 'overview', '/projects': 'projects', '/projects/alpha': 'projects', '/calls/refused': 'calls', '/calls': 'calls', '/calls/100003': 'calls', '/calls/refused-1': 'calls', '/accounts': 'accounts', '/accounts/new': 'accounts', '/settings': 'settings', '/sign-in': null }
  expect(Object.fromEntries(Object.keys(want).map((path) => [path, navKeyOf(path)]))).toEqual(want)
  await mount('/calls/refused')
  expect(within(nav()).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.querySelector('.rail__text')?.textContent)).toEqual(['调用记录'])
})

test('every page answers with its own content and none says it is not provided', async () => {
  for (const path of ['/', '/calls', '/calls/100003', '/calls/refused', '/projects/alpha']) {
    await mount(path)
    const main = document.querySelector('main') as HTMLElement
    await waitFor(() => expect(main.textContent).not.toContain('正在读取'))
    expect(main.textContent, path).not.toContain('尚未提供')
    expect(main.textContent?.length, path).toBeGreaterThan(20)
    await leave()
  }
})

const open = async () => {
  fireEvent.click(await screen.findByRole('button', { name: '搜索项目、账号、key 或调用 ID' }))
  return screen.findByRole('combobox')
}
const hits = () => [...document.querySelectorAll('.cmd__group')].map((g) => [g.getAttribute('aria-label'), [...g.querySelectorAll('[role="option"]')].map((o) => o.textContent)])

test('search finds accounts by ID and keys by ID', async () => {
  const keys = [{ ...config.keys[0], id: 'team-key' }, { ...config.keys[0], id: 'lab-key' }]
  await mount('/accounts/z-1', {
    accounts: async () => ({ ...(await first.accounts()), accounts: [{ ...one, id: 'z-1' }, { ...one, id: 'zz-two' }, { ...one, id: 'other' }] }),
    config: async () => ({ ...config, keys }),
  })
  const input = await open()
  fireEvent.change(input, { target: { value: 'z-1' } })
  expect(hits()).toEqual([['账号', ['z-1']]])
  fireEvent.change(input, { target: { value: 'zz' } })
  expect(hits()).toEqual([['账号', ['zz-two']]])
  fireEvent.change(input, { target: { value: 'lab-key' } })
  expect(hits()).toEqual([['key', ['lab-key']]])
  for (const [q, page] of [['概览', '概览'], ['项目', '项目'], ['projects', '项目'], ['调用记录', '调用记录'], ['calls', '调用记录'], ['accounts', '模型与账号'], ['设置', '设置']]) {
    fireEvent.change(input, { target: { value: q } })
    expect(hits(), q).toEqual([['页面', [page]]])
  }
  fireEvent.change(input, { target: { value: 'nowhere' } })
  expect(hits()).toEqual([])
  expect(screen.getByText('没有匹配“nowhere”的结果')).toBeTruthy()
})

test('a typed call ID says it is being looked up until the answer, and never that nothing matches meanwhile', async () => {
  let fail = () => {}
  await mount('/accounts/z-1', { call: () => new Promise((_, no) => (fail = () => no({ code: 'call_not_found', status: 404 }))) })
  const input = await open()
  fireEvent.change(input, { target: { value: '1234567890123' } })
  expect(document.querySelector('.cmd__looking[role="status"]')?.textContent).toBe('正在查找调用…')
  expect(document.querySelector('.cmd__empty')).toBeNull()
  await waitFor(() => expect(asked('call')).toHaveLength(1))
  await act(async () => fail())
  expect(document.querySelector('.cmd__looking')).toBeNull()
  expect(document.querySelector('.cmd__empty')?.textContent).toMatch(/没找到这次调用/)
  fireEvent.change(input, { target: { value: '12x' } })
  expect(document.querySelector('.cmd__looking')).toBeNull()
  expect(document.querySelector('.cmd__empty')?.textContent).toMatch(/调用 ID 只含数字/)
})

test('keys that are not listed give no key hit; a typed call ID offers that call and opens it', async () => {
  await mount('/accounts/z-1', { config: async () => ({ ...config, keys: [], keys_listed: false, keys_complete: false, keys_error: 'failed' }) })
  const input = await open()
  fireEvent.change(input, { target: { value: 'key' } })
  expect(hits()).toEqual([])
  fireEvent.change(input, { target: { value: '100003' } })
  const option = await screen.findByRole('option', { name: /100003/ })
  fireEvent.click(option)
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls/100003'))
  expect(router.state.location.search).toMatchObject({ process: expect.stringMatching(/^\d{4}-.*\.\d{9}Z$/) })
})

test('project search lists the projects of the ledger and the running ones, and says what it covers when the ledger cannot be read', async () => {
  const status = await first.status()
  const live = { status: async () => ({ ...status, running_projects: ['live-only'] }) }
  await mount('/accounts/z-1', live)
  let input = await open()
  fireEvent.change(input, { target: { value: 'live' } })
  await waitFor(() => expect(hits()).toEqual([['项目', ['live-only']]]))
  expect(document.querySelector('.cmd__foot')?.textContent).not.toContain('账本读不到')
  await leave()
  cleanup()
  await mount('/accounts/z-1', { ...live, callsStats: async () => Promise.reject({ code: 'ledger_unavailable', status: 503 }) })
  input = await open()
  fireEvent.change(input, { target: { value: 'live' } })
  await waitFor(() => expect(hits()).toEqual([['项目', ['live-only']]]))
  await waitFor(() => expect(document.querySelector('.cmd__foot')?.textContent).toContain('账本读不到：项目只列出正在运行的'))
})

import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../app/router'
import { TooltipProvider } from '../components/ui/tooltip'
import type { AdminApi } from '../data/api'
import { injectBackend } from '../data/backend'
import { backend as fake } from '../data/fake'
import { createWorld } from '../mock/contract/world'

const first = createWorld()
const detail = await first.account('glm-main')
let shown = false
async function mount(path: string, over: Partial<AdminApi> = {}) {
  injectBackend({ ...fake, ...createWorld(), account: async (id: string) => ({ ...detail, id }), ...over, probeSession: async () => {}, confirmSession: async () => {} })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
  await act(() => router.load())
  shown = true
}
beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  injectBackend(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** Words the project settings must never use: a project's account list binds only that project, so no account is "only for" one, and an account has no rules tab. */
const NEVER = [/只给/, /专用/, /只供/]
const none = (where: string) => {
  const body = document.body.textContent ?? ''
  for (const re of NEVER) expect(body, `${where}: ${re}`).not.toMatch(re)
  for (const role of ['link', 'button', 'tab', 'menuitem', 'option', 'heading'] as const) for (const re of NEVER) expect(screen.queryAllByRole(role, { name: re }), `${where}: ${role} ${re}`).toEqual([])
}
const project = (name: string, accounts: string[] | null) => ({ name, source: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts })
const withLists = (...projects: ReturnType<typeof project>[]): Partial<AdminApi> => ({ config: async () => ({ ...(await first.config()), projects }) })
const snippet = (id: string) => `projects:\n  my-project:\n    accounts: [${id}]`
const nextStep = () => document.querySelector('.acct-next')

test('the account list says whose list an account is on and nothing exclusive', async () => {
  await mount('/accounts', withLists(project('eval', ['glm-main'])))
  await screen.findByRole('table', { name: '账号，按模型分组' })
  await waitFor(() => expect(document.querySelector('.acct-cell[href$="/accounts/glm-main"] .acct-cell__tag')?.textContent).toBe('eval 的名单'))
  expect(document.querySelectorAll('.acct-cell__tag')).toHaveLength(1)
  none('list')
})

test('the account detail without projects says so and gives the next step with its snippet; with projects it gives none; an account has no rules tab', async () => {
  await mount('/accounts/glm-main?tab=rules', { callsStats: async (q) => ({ ...(await first.callsStats(q)), groups: [] }) })
  expect(await screen.findByText('过去 24 小时没有项目用它')).toBeTruthy()
  expect(screen.getAllByRole('tab').map((t) => t.textContent)).toEqual(['概况', expect.stringMatching(/^最近失败\d+$/), '配置'])
  expect(screen.getByRole('tab', { name: '概况' }).getAttribute('aria-selected')).toBe('true')
  await waitFor(() => expect(nextStep()?.querySelector('pre')?.textContent).toBe(snippet('glm-main')))
  expect(nextStep()?.textContent).toContain('要让某个项目只用某几个账号，把它们写进这个项目的账号名单；别的项目不受影响')
  expect(within(nextStep() as HTMLElement).getByRole('button', { name: '复制配置片段' })).toBeTruthy()
  expect(nextStep()?.textContent).toContain('配置里已有 projects: 时，只抄 my-project: 起的两行；已有这个项目时，只抄 accounts: 一行；项目已写了 accounts: 时，把账号加进那一行的列表')
  none('detail')
  await act(() => router.navigate({ to: '/sign-in' }))
  cleanup()
  await mount('/accounts/glm-main')
  await screen.findByRole('tab', { name: '概况' })
  await waitFor(() => expect(document.querySelector('.panel tbody tr')).not.toBeNull())
  expect(nextStep()).toBeNull()
})

test('an account on a list that no project used says whose list it is on, with no snippet', async () => {
  await mount('/accounts/glm-main', { ...withLists(project('eval', ['glm-main']), project('lab', ['glm-main'])), callsStats: async (q) => ({ ...(await first.callsStats(q)), groups: [] }) })
  await waitFor(() => expect(nextStep()?.textContent).toBe('写进了 eval、lab 的账号名单；名单只约束写它的项目，没写名单的项目照样能用这个号'))
  expect(nextStep()?.querySelector('pre')).toBeNull()
  expect([...(nextStep()?.querySelectorAll('.mono') ?? [])].map((x) => x.textContent)).toEqual(['eval', 'lab'])
  none('detail, listed')
})

test('the add form gives the next step only after the save, with the id it saved', async () => {
  await mount('/accounts/new?preset=glm-coding')
  fireEvent.change(await screen.findByLabelText('API key'), { target: { value: 'TEST-ONLY-key' } })
  expect(nextStep()).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  expect(await screen.findByText('已保存为')).toBeTruthy()
  const id = (document.querySelector('.acct-form__out .mono')?.textContent ?? '').trim()
  await waitFor(() => expect(nextStep()?.querySelector('pre')?.textContent).toBe(snippet(id)))
  none('add, saved')
})

test('a saved account whose test failed gets the failure and no next step', async () => {
  await mount('/accounts/new?preset=glm-coding', { refreshModels: async (b) => ({ account: b.account, result: 'failed', discovery: { models: null, fetched_at: null, attempted_at: null, last_error: 'http_status', last_error_status: 401 } }) })
  fireEvent.change(await screen.findByLabelText('API key'), { target: { value: 'TEST-ONLY-key' } })
  fireEvent.click(screen.getByRole('button', { name: '测试并保存' }))
  expect(await screen.findByText('已保存为')).toBeTruthy()
  await waitFor(() => expect(document.querySelector('.acct-form__out')?.textContent).toContain('401'))
  expect(nextStep()).toBeNull()
})

test('search offers no hidden item, and the page list holds only the pages that exist', async () => {
  await mount('/accounts')
  fireEvent.click(await screen.findByRole('button', { name: '搜索项目、账号、key 或调用 ID' }))
  const input = await screen.findByRole('combobox')
  await waitFor(() => expect(document.querySelector('.cmd__group[aria-label="页面"]')?.textContent).toBe('页面项目调用账号设置'))
  for (const q of ['规矩', '只给', '默认用', 'rules']) {
    fireEvent.change(input, { target: { value: q } })
    expect(document.querySelectorAll('[role="option"]'), q).toHaveLength(0)
  }
  none('search')
})

test('the refused page names no row and no link for the calls that named none in its block by named project', async () => {
  const base = await first.callsStats({ outcome: 'refused', period: '7d' } as never)
  await mount('/calls/refused', { callsStats: async (q) => (q.dimension === 'declared_project' ? { ...base, groups: ['none', 'ghost'].map((key, i) => ({ ...(base.total as object), buckets: [], key, calls: 5 - i })) } : first.callsStats(q)) as never })
  await waitFor(() => expect(screen.getByText('按报的项目')).toBeTruthy())
  await waitFor(() => expect(screen.getAllByText('ghost').length).toBeGreaterThan(0))
  const main = document.querySelector('main') as HTMLElement
  expect((screen.getByText('按报的项目').closest('section') as HTMLElement).textContent).not.toContain('未报项目')
  expect([...main.querySelectorAll('a')].filter((a) => (a.getAttribute('href') ?? '').includes('declared_project=none'))).toEqual([])
})

test.each(['zh-CN', 'en'])('the %s texts have no key for an exclusive account and no exclusive word', (lng) => {
  for (const key of ['pool.only', 'pool.onlyFor']) expect(i18n.exists(key, { ns: 'accounts', lng }), key).toBe(false)
  const bundle = JSON.stringify(i18n.getResourceBundle(lng, 'accounts'))
  for (const word of lng === 'en' ? [/Only for/, /reserved for/i] : NEVER) expect(bundle).not.toMatch(word)
})

test.each([
  ['zh-CN', '配置里已有 <c>projects:</c> 时，只抄 <c>my-project:</c> 起的两行；已有这个项目时，只抄 <c>accounts:</c> 一行；项目已写了 <c>accounts:</c> 时，把账号加进那一行的列表'],
  ['en', 'If the configuration already has <c>projects:</c>, copy only the two lines from <c>my-project:</c>; if it already has the project, copy only the <c>accounts:</c> line; if the project already has <c>accounts:</c>, add the account to that list'],
])('the %s merge note names all three cases, the last being a project that already has accounts', (lng, text) => {
  expect(i18n.getResource(lng, 'accounts', 'lists.merge')).toBe(text)
})

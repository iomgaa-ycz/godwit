import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import type { AccountRow } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { createWorld } from '../../mock/contract/world'

const first = createWorld()
const tpl: AccountRow = (await first.accounts()).accounts[0]
const LATER = '2026-12-17T10:00:00Z'
const acct = (id: string, o: Partial<AccountRow> = {}): AccountRow => ({
  ...tpl,
  id,
  models: ['glm-5.3'],
  configured_models: ['glm-5.3'],
  auto_models: false,
  source_tags: [],
  discovery: null,
  quota: null,
  preset: null,
  state: 'normal',
  state_reason: null,
  recovers_at: null,
  cooldown_until: null,
  needs_person: false,
  credential_locked: false,
  callable: true,
  can_restore_quota: false,
  admission: { active: 0, queued: 0 },
  limits: { ...tpl.limits, max_concurrency: 4 },
  ...o,
})
const seen: Record<string, unknown[]> = {}
const count = (name: string): number => (seen[name] ?? []).length
const spy = <T extends object>(api: T): T =>
  Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T
let shown = false
async function mount(rows: AccountRow[], over: Partial<AdminApi> = {}, path = '/accounts') {
  let current = rows
  injectBackend({
    ...fake,
    ...spy({
      ...first,
      accounts: async () => ({ ...(await first.accounts()), accounts: current }),
      status: async () => ({ ...(await first.status()), queued: 7, in_flight: 9 }),
      ...over,
    }),
    probeSession: fake.probeSession,
    confirmSession: fake.confirmSession,
  })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await act(() => router.load())
  shown = true
  await screen.findByRole('table', { name: '账号，按模型分组' })
  return { set: (next: AccountRow[]) => (current = next) }
}
beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] }))
afterEach(async () => {
  if (shown) await act(() => router.navigate({ to: '/sign-in' }))
  shown = false
  cleanup()
  injectBackend(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
  window.localStorage.clear()
  for (const k of Object.keys(seen)) delete seen[k]
})

const table = () => screen.getByRole('table', { name: '账号，按模型分组' })
const idsIn = (of: ParentNode) => [...of.querySelectorAll('td.table__primary .mono')].map((e) => e.textContent)
const ids = () => idsIn(table())
const rowOf = (id: string): HTMLElement =>
  [...table().querySelectorAll('tbody tr:not(.tgroup__head)')].find((r) => r.querySelector('td.table__primary .mono')?.textContent === id) as HTMLElement
const layout = () =>
  Object.fromEntries([...table().querySelectorAll('tbody.tgroup')].map((g) => [g.querySelector('.tgroup__name')?.textContent, idsIn(g)]))
const band = (name: string): HTMLElement => within(table()).getByRole('button', { name: new RegExp(`^${name}`) })
const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
const cap = (max: number, active: number, queued = 0) => ({ limits: { ...tpl.limits, max_concurrency: max }, admission: { active, queued } })

const MIX = [
  acct('n-1'),
  acct('n-2'),
  acct('n-3', { state: 'quota_tight', state_reason: 'quota_tight' }),
  acct('r-cool', { state: 'cooling', state_reason: 'rate_limit', recovers_at: LATER, callable: false }),
  acct('r-quota', { state: 'quota_exhausted', state_reason: 'quota', recovers_at: LATER, callable: false, can_restore_quota: true }),
  acct('r-break', { state: 'breaker_open', state_reason: 'breaker', recovers_at: LATER, callable: false }),
  acct('r-half', { state: 'half_open', state_reason: 'breaker', callable: false }),
  acct('a-cool', { state: 'cooling', state_reason: 'balance_low', recovers_at: LATER, needs_person: true, callable: false }),
  acct('a-low', { state: 'low_balance', state_reason: 'balance_low', needs_person: true, callable: false }),
  acct('a-lock', { state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true, callable: false }),
]

test('the three counts are links that filter the table; a cooling account that needs a person is in the third, not the second', async () => {
  await mount(MIX)
  const group = within(screen.getByRole('group', { name: '账号状态' }))
  const link = (name: string) => group.getByRole('link', { name: new RegExp(`^${name}`) })
  expect(['正常', '恢复中', '要处理'].map((n) => [link(n).textContent, link(n).getAttribute('href')])).toEqual([
    ['正常3', '/admin/accounts?bucket=normal'],
    ['恢复中4', '/admin/accounts?bucket=resting'],
    ['要处理3', '/admin/accounts?bucket=attention'],
  ])
  expect([rowOf('r-cool').textContent, rowOf('r-break').textContent, rowOf('r-quota').textContent, rowOf('r-half').textContent]).toEqual([
    expect.stringMatching(/冷却到 \d\d:\d\d/),
    expect.stringMatching(/后恢复/),
    expect.stringMatching(/\d\d:\d\d 恢复/),
    expect.stringContaining('试探中'),
  ])
  expect(rowOf('r-half').textContent).not.toMatch(/恢复时刻未知|后恢复/)
  expect(rowOf('r-break').textContent).toMatch(/( 秒| 分| 小时)后恢复/)
  expect(table().querySelector('.acct-marks')?.textContent).toBe('可用 3/10恢复中 4要处理 3')
  for (const [name, want] of [
    ['要处理', ['a-cool', 'a-low', 'a-lock']],
    ['恢复中', ['r-cool', 'r-quota', 'r-break', 'r-half']],
    ['正常', ['n-1', 'n-2', 'n-3']],
  ] as const) {
    fireEvent.click(link(name))
    await waitFor(() => expect(ids()).toEqual(want))
  }
})

test('every account is in one group, by the first configured model it serves; undiscovered is not the same as no models', async () => {
  const rows = [
    acct('glm-a'),
    acct('multi', { models: ['zzz-extra', 'MiniMax-M3'] }),
    acct('deep', { models: ['deepseek-v4-pro'] }),
    acct('zed', { models: ['zzz-only'] }),
    acct('abc', { models: ['aaa-only'] }),
    acct('fresh', { models: [], auto_models: true }),
    acct('empty', { models: [] }),
  ]
  await mount(rows)
  expect(layout()).toEqual({
    'glm-5.3': ['glm-a'],
    'MiniMax-M3': ['multi'],
    'deepseek-v4-pro': ['deep'],
    'aaa-only': ['abc'],
    'zzz-only': ['zed'],
    尚未发现模型: ['fresh'],
    没有可用模型: ['empty'],
  })
  expect(rowOf('multi').textContent).toContain('另服务 1 个模型')
})

test('the columns include inline concurrency slots, preset name, state, meter, and 24-hour strip', async () => {
  const quota = { windows: [{ name: '5h', used_percent: 42, resets_at: LATER, span_seconds: 18000 }], observed_at: LATER }
  await mount([acct('p-glm', { preset: 'glm-coding', quota, ...cap(4, 3, 1) }), acct('p-custom', cap(0, 2)), acct('p-idle', { preset: 'deepseek' })])
  expect([...table().querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['账号', '状态', '并发在途', '额度或余额', '-24h24 小时现在'])
  await waitFor(() => expect(rowOf('p-idle').querySelectorAll('.band__hour')).toHaveLength(24))
  expect(count('events')).toBe(1)
  expect(seen.callsStats).toEqual([
    { dimension: 'account', period: 'last:24h' },
    { dimension: 'model', period: 'last:24h' },
    { dimension: 'model', outcome: 'refused', start_time: expect.any(String), end_time: expect.any(String) },
  ])
  expect(rowOf('p-glm').textContent).toContain('3 / 4 · 排 1')
  expect(rowOf('p-custom').textContent).toContain('2 / 不限')
  expect(rowOf('p-glm').textContent).toContain('5h42%')
  expect([...table().querySelectorAll('thead th')].map((th) => th.className.includes('table__fit'))).toEqual([false, true, true, true, false])
  const meter = within(rowOf('p-glm')).getByRole('button', { name: /^5h/ })
  expect(meter.textContent).not.toMatch(/重置|剩/)
  fireEvent.click(meter)
  expect(document.querySelector('.figcard')?.textContent).toMatch(/^上游额度5 小时窗口已用 42%，剩 58%重置时间.*\d\d:\d\d$/)
  expect(rowOf('p-custom').textContent).toMatch(/自定义端点.*正常/)
})

test('24h model stability strip keeps all-cooldown hours as cooldown (never escalated to breaker) and lists project allowlists inline in rows', async () => {
  const projects = [
    { name: 'alpha', origin: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts: ['n-1'] },
  ]
  const baseEvents = await first.events({ period: 'last:24h', limit: 500 })
  const spanFrom = baseEvents.window.from
  const spanTo = baseEvents.window.to
  const coolOnlyEvents = {
    ...baseEvents,
    events: [
      {
        id: 'ev-cool-only',
        kind: 'rate_limited',
        started_at: spanFrom,
        ended_at: spanTo,
        recovers_at: null,
        accounts: ['n-1'],
        models: ['glm-5.3'],
        account_spans: [{ account: 'n-1', channel: 'cooldown', started_at: spanFrom, ended_at: spanTo }],
        affected_calls: 0,
        recovered_calls: 0,
        lost_calls: 0,
        projects: [],
        recovery: 'over',
      },
    ],
  }
  await mount([acct('n-1', { models: ['glm-5.3'], ...cap(4, 2) })], {
    config: async () => ({ ...(await first.config()), projects }),
    events: async () => coolOnlyEvents as never,
  })
  await waitFor(() => expect(document.querySelector('.acct-mcard')).not.toBeNull())
  const card = document.querySelector('.acct-mcard') as HTMLElement
  expect(card.textContent).toContain('glm-5.3')
  expect(card.textContent).toContain('1 / 1')
  expect(card.textContent).toContain('并发在途 2 / 4')
  expect(card.querySelectorAll('.band__hour--cooldown').length).toBeGreaterThan(0)
  expect(card.querySelectorAll('.band__hour--breaker')).toHaveLength(0)
  expect(rowOf('n-1').textContent).toContain('项目名单 alpha')
})

test('a narrow screen keeps the name and the meter; an account that is not normal says so under its name, its button outside the link', async () => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 767px)', media: query, addEventListener() {}, removeEventListener() {} }))
  await mount(MIX)
  expect([...table().querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['账号', '额度或余额'])
  expect([seen.callsStats, screen.queryByRole('button', { name: '图例' })]).toEqual([undefined, null])
  expect(MIX.filter((a) => rowOf(a.id).querySelector('.acct-row__state')).map((a) => a.id)).toEqual(MIX.filter((a) => a.state !== 'normal').map((a) => a.id))
  expect(rowOf('r-break').querySelector('td')?.textContent).toMatch(/后恢复/)
  expect(within(rowOf('r-quota')).getByRole('button').closest('a')).toBeNull()
})

test("a model's band opens and closes its accounts and keeps its counts either way; this browser remembers, and one button does all", async () => {
  const rows = [
    acct('g-1'),
    acct('g-2', { state: 'cooling', recovers_at: LATER, callable: false }),
    acct('d-1', { models: ['deepseek-v4-pro'], state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true, callable: false }),
  ]
  await mount(rows)
  expect([band('glm-5.3').textContent, band('deepseek-v4-pro').textContent]).toEqual(['glm-5.3可用 1/2恢复中 1', 'deepseek-v4-pro可用 0/1要处理 1'])
  fireEvent.click(band('glm-5.3'))
  expect([ids(), band('glm-5.3').getAttribute('aria-expanded'), band('glm-5.3').textContent]).toEqual([['d-1'], 'false', 'glm-5.3可用 1/2恢复中 1'])
  await act(() => router.navigate({ to: '/sign-in' }))
  cleanup()
  await mount(rows)
  expect([ids(), band('glm-5.3').getAttribute('aria-expanded')]).toEqual([['d-1'], 'false'])
  fireEvent.click(screen.getByRole('button', { name: '全部收起' }))
  expect(ids()).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: '全部展开' }))
  expect(ids()).toEqual(['g-1', 'g-2', 'd-1'])
  expect(window.localStorage.getItem('godwit.accounts.closed')).toBeNull()
})

test('a filter opens every model it leaves, and closing one under it is not remembered', async () => {
  window.localStorage.setItem('godwit.accounts.closed', '["model:GLM-5.3"]')
  await mount(MIX)
  expect(ids()).toEqual([])
  fireEvent.click(within(screen.getByRole('group', { name: '账号状态' })).getByRole('link', { name: /^要处理/ }))
  await waitFor(() => expect(ids()).toEqual(['a-cool', 'a-low', 'a-lock']))
  fireEvent.click(band('glm-5.3'))
  expect(ids()).toEqual([])
  expect(window.localStorage.getItem('godwit.accounts.closed')).toBe('["model:GLM-5.3"]')
  fireEvent.click(within(screen.getByRole('group', { name: '账号状态' })).getByRole('link', { name: /^恢复中/ }))
  await waitFor(() => expect(ids()).toEqual(['r-cool', 'r-quota', 'r-break', 'r-half']))
})

test('a kept choice that cannot be read closes nothing', async () => {
  window.localStorage.setItem('godwit.accounts.closed', '{"model:GLM-5.3"')
  await mount([acct('g-1')])
  expect(ids()).toEqual(['g-1'])
})

test('the accounts and status are read every 3 seconds, also under reduced motion, and the table follows', async () => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('reduce'), media: query, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  const page = await mount([acct('x-1', { state: 'cooling', recovers_at: LATER, callable: false }), acct('x-2')])
  const [accounts, status] = [count('accounts'), count('status')]
  await advance(2500)
  expect([count('accounts'), count('status')]).toEqual([accounts, status])
  page.set([acct('x-1'), acct('x-2')])
  await advance(600)
  await waitFor(() => expect([count('accounts'), count('status')]).toEqual([accounts + 1, status + 1]))
  await waitFor(() => expect(within(screen.getByRole('group', { name: '账号状态' })).getByRole('link', { name: /^恢复中/ }).textContent).toBe('恢复中0'))
})

test('links to the detail: an ID that reads as the add page goes to its own detail path, any other ID to the plain one', async () => {
  const names = ['new', 'New', 'NEW', 'by', 'edit', 'qwen.backup', '12']
  await mount(names.map((id) => acct(id)))
  expect(names.map((id) => within(rowOf(id)).getAllByRole('link')[0].getAttribute('href'))).toEqual([
    '/admin/accounts/new/detail',
    '/admin/accounts/New/detail',
    '/admin/accounts/NEW/detail',
    '/admin/accounts/by',
    '/admin/accounts/edit',
    '/admin/accounts/qwen.backup',
    '/admin/accounts/12',
  ])
})

const cells = (id: string): (string | null)[] => [...rowOf(id).querySelectorAll('td')].map((c) => c.textContent)
test('a meter with no reading yet is not "no meter": the preset says whether one will come, a custom endpoint has none, and every currency of a balance shows', async () => {
  const money = (currency: string, total: string) => ({ currency, total, granted: '0', topped_up: total })
  await mount([
    acct('m-wait', { preset: 'glm-coding' }),
    acct('m-none', { preset: 'openai' }),
    acct('m-custom'),
    acct('m-two', { preset: 'deepseek', quota: { windows: [], observed_at: LATER, balances: [money('CNY', '0.10'), money('USD', '-2')] } }),
  ])
  await waitFor(() => expect(cells('m-none')[3]).toContain('无额度接口'))
  expect([cells('m-wait')[3], cells('m-custom')[3]]).toEqual(['还没有读数', expect.stringContaining('无额度接口')])
  expect(cells('m-two')[3]).toMatch(/CNY 0\.10.*USD -2/)
})

const day = (over: (a: Awaited<ReturnType<typeof first.events>>) => unknown) => ({ events: async (q: Parameters<typeof first.events>[0]) => over(await first.events(q)) }) as unknown as Partial<AdminApi>

test('a ledger that keeps only part of the day says from when, and not that the numbers are only part of it', async () => {
  await mount([acct('w-1')], day((a) => ({ ...a, window: { ...a.window, clipped: true, requested_from: '2026-12-16T00:00:00.000000000Z' } })))
  expect((await screen.findByText(/^记录始于 /)).closest('.band-limits')?.textContent, 'the moment and nothing about the numbers').toMatch(/^记录始于 [\d\-/: ]+$/)
})

test.each([
  ['starts after it ends', '2099-01-01T00:00:00.000000000Z'],
  ['starts where it ends', null],
])('a span that %s, which the ledger has nothing for, is "no ledger", not an account without events', async (_, from) => {
  await mount([acct('w-1')], day((a) => ({ ...a, window: { ...a.window, from: from ?? a.window.to } })))
  await waitFor(() => expect(cells('w-1')[4]).toBe('这段时间没有账'))
})

test('while the first 24-hour answer is on its way the cell says reading, not that nothing happened', async () => {
  await mount([acct('w-1')], { events: () => new Promise(() => undefined) })
  expect(cells('w-1')[4]).toBe('正在读取')
})

test('more events than the answer holds are said in one line under the table, and nothing is said of an answer marked partial', async () => {
  await mount([acct('w-1')], day((a) => ({ ...a, total: 501, events: a.events, partial: true })))
  const line = (await screen.findByText('24 小时内的事超过 500 件，只画了最近 500 件')).closest('.band-limits')
  expect(line?.textContent).toBe('24 小时内的事超过 500 件，只画了最近 500 件')
  expect(table().compareDocumentPosition(line as Element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  cleanup()
  await mount([acct('w-1')], day((a) => ({ ...a, partial: true })))
  await waitFor(() => expect(rowOf('w-1').querySelector('.band')).not.toBeNull())
  expect(document.querySelector('.band-limits')).toBeNull()
})

test('the accounts that need a person are shaded in the full list and not in the list filtered to them', async () => {
  await mount(MIX)
  expect(['a-cool', 'a-low', 'a-lock'].map((id) => rowOf(id).classList.contains('is-alert'))).toEqual([true, true, true])
  expect(['n-1', 'r-cool'].map((id) => rowOf(id).classList.contains('is-alert'))).toEqual([false, false])
})

test('the list filtered to the accounts that need a person shades none of its rows', async () => {
  await mount(MIX, {}, '/accounts?bucket=attention')
  expect(table().querySelectorAll('tbody tr:not(.tgroup__head)').length).toBe(3)
  expect(table().querySelectorAll('tr.is-alert')).toHaveLength(0)
})

test('a row shows its first source tags in Mono and counts the rest; one without any shows none', async () => {
  await mount([acct('tagged', { source_tags: ['cn', 'shared', 'vip', 'relay', 'lab'] }), acct('plain')])
  const chips = within(rowOf('tagged')).getByRole('group', { name: '分组标签' })
  expect([...chips.querySelectorAll('.chip.mono')].map((c) => c.textContent)).toEqual(['cn', 'shared', 'vip'])
  expect(within(chips).getByText('+2').title).toBe('relay, lab')
  expect(rowOf('plain').querySelector('.acct-tags')).toBeNull()
  expect(within(table()).getAllByRole('columnheader').filter((h) => h.getAttribute('scope') === 'col').length).toBeLessThanOrEqual(8)
})

test('a normal account that is not callable counts as resting in the group badge and model strip', async () => {
  await mount([acct('m-cool', { models: ['glm-5.3'], state: 'normal', callable: false })])
  expect(band('glm-5.3').textContent).toBe('glm-5.3可用 0/1恢复中 1')
  await waitFor(() => expect(document.querySelector('.acct-mcard')?.textContent).toContain('0 / 1'))
})

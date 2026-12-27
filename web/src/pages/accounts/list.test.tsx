import { setLang } from '../../i18n'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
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
  ...tpl, id, models: ['glm-5.3'], configured_models: ['glm-5.3'], auto_models: false, discovery: null, quota: null, preset: null, state: 'normal', state_reason: null, recovers_at: null,
  cooldown_until: null, needs_person: false, credential_locked: false, callable: true, can_restore_quota: false, admission: { active: 0, queued: 0 }, limits: { ...tpl.limits, max_concurrency: 4 }, ...o,
})
const seen: Record<string, unknown[]> = {}
const count = (name: string): number => (seen[name] ?? []).length
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T
let shown = false
async function mount(rows: AccountRow[], over: Partial<AdminApi> = {}, path = '/accounts') {
  let current = rows
  injectBackend({ ...fake, ...spy({ ...first, accounts: async () => ({ ...(await first.accounts()), accounts: current }), status: async () => ({ ...(await first.status()), queued: 7, in_flight: 9 }), ...over }), probeSession: async () => {}, confirmSession: async () => {} })
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin${path}`] }) })
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><RouterProvider router={router} /></TooltipProvider></QueryClientProvider>)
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
const rowOf = (id: string): HTMLElement => [...table().querySelectorAll('tbody tr:not(.tgroup__head)')].find((r) => r.querySelector('td.table__primary .mono')?.textContent === id) as HTMLElement
const layout = () => Object.fromEntries([...table().querySelectorAll('tbody.tgroup')].map((g) => [g.querySelector('.tgroup__name')?.textContent, idsIn(g)]))
const band = (name: string): HTMLElement => within(table()).getByRole('button', { name: new RegExp(`^${name}`) })
const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
const MIX = [
  acct('n-1'), acct('n-2'), acct('n-3', { state: 'quota_tight', state_reason: 'quota_tight' }),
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
  expect(['正常', '恢复中', '要处理'].map((n) => [link(n).textContent, link(n).getAttribute('href')])).toEqual([['正常3', '/admin/accounts?bucket=normal'], ['恢复中4', '/admin/accounts?bucket=resting'], ['要处理3', '/admin/accounts?bucket=attention']])
  expect([rowOf('r-cool').textContent, rowOf('r-break').textContent, rowOf('r-quota').textContent, rowOf('r-half').textContent]).toEqual([expect.stringMatching(/冷却到 \d\d:\d\d/), expect.stringMatching(/后恢复/), expect.stringMatching(/\d\d:\d\d 恢复/), expect.stringContaining('恢复时刻未知')])
  for (const [name, want] of [['要处理', ['a-cool', 'a-low', 'a-lock']], ['恢复中', ['r-cool', 'r-quota', 'r-break', 'r-half']], ['正常', ['n-1', 'n-2', 'n-3']]] as const) {
    fireEvent.click(link(name))
    await waitFor(() => expect(ids()).toEqual(want))
  }
})

test('every account is in one group, by the first configured model it serves; undiscovered is not the same as no models', async () => {
  const rows = [acct('glm-a'), acct('multi', { models: ['zzz-extra', 'MiniMax-M3'] }), acct('deep', { models: ['deepseek-v4-pro'] }), acct('zed', { models: ['zzz-only'] }), acct('abc', { models: ['aaa-only'] }), acct('fresh', { models: [], auto_models: true }), acct('empty', { models: [] })]
  await mount(rows)
  expect(layout()).toEqual({ 'glm-5.3': ['glm-a'], 'MiniMax-M3': ['multi'], 'deepseek-v4-pro': ['deep'], 'aaa-only': ['abc'], 'zzz-only': ['zed'], 尚未发现模型: ['fresh'], 没有可用模型: ['empty'] })
  expect(rowOf('multi').textContent).toContain('另服务 1 个模型')
})

test('the columns: preset name or custom endpoint, state word, meter, and the 24-hour strip, whose calls come from one read for all accounts', async () => {
  const quota = { windows: [{ name: '5h', used_percent: 42, resets_at: LATER, span_seconds: 18000 }], observed_at: LATER }
  await mount([acct('p-glm', { preset: 'glm-coding', quota }), acct('p-custom'), acct('p-idle', { preset: 'deepseek' })])
  expect([...table().querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['账号', '状态', '额度或余额', '-24h24 小时现在'])
  await waitFor(() => expect(rowOf('p-idle').querySelectorAll('.band__hour')).toHaveLength(24))
  expect([seen.callsStats, count('events')]).toEqual([[{ dimension: 'account', period: 'last:24h' }], 1])
  expect(rowOf('p-glm').textContent).toContain('5 小时42%')
  expect(rowOf('p-custom').textContent).toMatch(/自定义端点.*正常/)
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

const pool = () => document.querySelector('.acct-pool') as HTMLElement
const chip = (id: string): HTMLElement => [...pool().querySelectorAll<HTMLElement>('.acct-cell')].find((c) => c.querySelector('.acct-cell__id')?.textContent === id) as HTMLElement
const chips = (of: ParentNode = pool()) => [...of.querySelectorAll('.acct-cell__id')].map((e) => e.textContent)
const load = (id: string): [string | null | undefined, number] => [chip(id).querySelector('.acct-cell__n')?.textContent, Number(chip(id).style.getPropertyValue('--load'))]
const cap = (max: number, active: number, queued = 0) => ({ limits: { ...tpl.limits, max_concurrency: max }, admission: { active, queued } })

test('the pool: a chip writes its calls in flight over its cap and draws the share taken; free slots never go below zero, no cap is said and draws nothing', async () => {
  await mount([acct('cap4', cap(4, 3)), acct('over', cap(2, 5)), acct('big', cap(64, 16)), acct('idle', cap(4, 0)), acct('open', cap(0, 12)), acct('open-idle', cap(0, 0))])
  expect(['cap4', 'over', 'big', 'idle', 'open', 'open-idle'].map(load)).toEqual([['3 / 4', 0.75], ['5 / 2', 1], ['16 / 64', 0.25], ['0 / 4', 0], ['12 / 不限', 0], ['0 / 不限', 0]])
  expect(['cap4', 'over', 'open', 'open-idle'].map((id) => [chip(id).hasAttribute('data-on'), chip(id).hasAttribute('data-full')])).toEqual([[true, false], [true, true], [true, false], [false, false]])
  for (const [id, words] of [['cap4', '在途 3 / 上限 4，空位 1'], ['over', '在途 5 / 上限 2，空位 0'], ['open-idle', '在途 0，并发不限']]) {
    fireEvent.focus(chip(id))
    expect((await screen.findAllByText(words)).length).toBeGreaterThan(0)
    fireEvent.blur(chip(id))
  }
})

test('the head of the pool counts calls from the gateway\'s status, never the sum of the accounts: one call can wait at several of them', async () => {
  await mount([acct('a-1', cap(4, 3, 3)), acct('a-2', cap(4, 1, 3)), acct('a-3', { callable: false, state: 'breaker_open', recovers_at: LATER })])
  await waitFor(() => expect(pool().querySelector('.acct-now')?.textContent).toMatch(/\d\d:\d\d:\d\d在途9排队7可用账号2\/3无可用模型\d/))
  expect([...pool().querySelectorAll('.acct-now a')].map((a) => a.getAttribute('href'))).toEqual(['/admin/calls?result=running', '/admin/calls?result=running&phase=queued'])
  expect(load('a-1')[0]).toBe('3 / 4 · 排 3')
  expect(pool().querySelector('.acct-prow')?.textContent).not.toMatch(/排 6|在途 4/)
})

test('with no account the pool is its head alone, with nothing to fold', async () => {
  await mount([])
  await waitFor(() => expect(pool().querySelector('.acct-now')?.textContent).toMatch(/可用账号0\/0/))
  expect(within(pool()).queryByRole('button', { name: /收起|展开/ })).toBeNull()
  expect(pool().classList.contains('is-collapsed')).toBe(true)
})

test('without the gateway\'s status the head says it has no counts, not zero', async () => {
  await mount([acct('a-1')], { status: () => Promise.reject({ code: 'internal_error', status: 500 }) })
  await waitFor(() => expect(pool().querySelector('.acct-now')?.textContent).toMatch(/在途—排队—可用账号1\/1无可用模型—/))
})

test('a chip that takes no calls says why and for how long; a low balance that still takes calls keeps its load beside the word', async () => {
  const soon = Date.parse((await first.accounts()).snapshot_at) + 46_000
  await mount([
    acct('b-1', { state: 'breaker_open', state_reason: 'breaker', recovers_at: new Date(soon).toISOString(), callable: false, ...cap(4, 2) }),
    acct('k-1', { state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true, callable: false }),
    acct('m-1', { state: 'low_balance', state_reason: 'balance_low', needs_person: true, callable: true, ...cap(0, 1) }),
  ])
  expect(chip('b-1').textContent).toMatch(/^b-1熔断 0:4\d· 2 在途$/)
  expect([chip('b-1').dataset.bucket, chip('k-1').dataset.bucket, chip('m-1').dataset.bucket]).toEqual(['resting', 'attention', 'attention'])
  expect([chip('k-1').textContent, chip('m-1').textContent]).toEqual(['k-1凭据锁定', 'm-1余额低1 / 不限'])
  expect(['b-1', 'k-1', 'm-1'].map((id) => chip(id).hasAttribute('data-out'))).toEqual([true, true, false])
})

test('a model is said to be out by the gateway, not by its own row: red in the pool and over its accounts when none serves it, amber when accounts of other groups still do', async () => {
  const out = { state: 'cooling', state_reason: 'rate_limit', recovers_at: LATER, callable: false } as const
  const rows = [acct('ok-1'), acct('ds-1', { models: ['deepseek-v4-pro'], ...out }), acct('mm-1', { models: ['MiniMax-M3'], ...out })]
  const row = (name: string) => [...pool().querySelectorAll('.acct-prow')].find((r) => r.querySelector('.acct-prow__name')?.textContent === name) as HTMLElement
  const says = (name: string) => [row(name).querySelector('.acct-prow__down')?.textContent, row(name).querySelector('.acct-prow__ok')?.className]
  await mount(rows, { status: async () => ({ ...(await first.status()), models_without_callable: ['MINIMAX-m3', 'not-grouped'] }) })
  await waitFor(() => expect(says('MiniMax-M3')).toEqual(['此刻没有账号能接这个模型', 'acct-prow__ok tone-bad']))
  expect(says('deepseek-v4-pro')).toEqual(['这组账号此刻都不能用，其他组还有账号能接这个模型', 'acct-prow__ok tone-warn'])
  expect(says('glm-5.3')).toEqual([undefined, 'acct-prow__ok'])
  expect([...pool().querySelectorAll('.acct-prow__name')].map((e) => e.textContent)).toEqual(['MiniMax-M3', 'deepseek-v4-pro', 'glm-5.3'])
  expect(['MiniMax-M3', 'deepseek-v4-pro', 'glm-5.3'].map((name) => band(name).querySelector('.badge')).map((b) => [b?.textContent, b?.className])).toEqual([['可用 0/1', 'badge badge--red'], ['可用 0/1', 'badge badge--gray'], ['可用 1/1', 'badge badge--gray']])
  const count = within(pool()).getByRole('button', { name: '无可用模型 2' })
  fireEvent.click(count)
  expect((await screen.findByRole('dialog')).textContent).toBe('此刻没有账号能接：MINIMAX-m3、not-grouped')
})

test('without the gateway\'s status a model row speaks for its own accounts alone', async () => {
  await mount([acct('ok-1'), acct('ds-1', { models: ['deepseek-v4-pro'], state: 'cooling', recovers_at: LATER, callable: false })], { status: () => Promise.reject({ code: 'internal_error', status: 500 }) })
  expect(pool().querySelector('.acct-prow__down')?.textContent).toBe('这组账号此刻都不能用')
})

test('the guide says how the pool is grouped and what a chip counts; the mark of a project list has its legend only when a chip carries it; a narrow screen writes 可用 by each count', async () => {
  const guide = () => pool().querySelector('.acct-pcols')?.textContent
  await mount([acct('n-1'), acct('n-2')])
  expect(guide()).toBe('模型可用按主模型分组 · 账号在途 / 上限')
  await act(() => router.navigate({ to: '/sign-in' }))
  cleanup()
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 767px)', media: query, addEventListener() {}, removeEventListener() {} }))
  const projects = [{ name: 'alpha', source: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts: ['n-1'] }]
  await mount([acct('n-1'), acct('n-2')], { config: async () => ({ ...(await first.config()), projects }) })
  await waitFor(() => expect(guide()).toBe('按主模型分组 · 账号在途 / 上限在项目名单里'))
  expect(pool().querySelector('.acct-prow__ok')?.textContent).toBe('可用 2/2')
  expect(pool().querySelector('.acct-prow__ok .sr-only')).toBeNull()
})

test('more than eight models fold: the ones in trouble stand first, and the fold says how many are left', async () => {
  const names = Array.from({ length: 10 }, (_, i) => `model-${i}`)
  await mount(names.map((m, i) => acct(`acct-${i}`, { models: [m], ...(i === 9 ? { state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true, callable: false } : {}) })))
  const models = () => [...pool().querySelectorAll('.acct-prow__name')].map((e) => e.textContent)
  expect(models()).toEqual(['model-9', ...names.slice(0, 7)])
  fireEvent.click(within(pool()).getByRole('button', { name: '展开其余 2 个模型' }))
  expect(models()).toEqual(['model-9', ...names.slice(0, 9)])
  fireEvent.click(within(pool()).getByRole('button', { name: '收起其余模型' }))
  expect(models()).toHaveLength(8)
})

test('more than ten accounts of a model fold: the troubled stand first, the busy stay in table order, and the fold opens that model in the table', async () => {
  const scrolled = vi.fn()
  Element.prototype.scrollIntoView = scrolled
  window.localStorage.setItem('godwit.accounts.closed', '["model:GLM-5.3"]')
  const rows = Array.from({ length: 14 }, (_, i) => acct(`s-${String(i).padStart(2, '0')}`, i === 12 ? cap(4, 2) : i === 13 ? { state: 'cooling', recovers_at: LATER, callable: false } : {}))
  await mount(rows, {}, '/accounts?bucket=resting')
  expect(chips()).toEqual([rows[13], ...rows.slice(0, 8), rows[12]].map((r) => r?.id))
  fireEvent.click(within(pool()).getByRole('button', { name: '+4 空闲' }))
  await waitFor(() => expect(ids()).toHaveLength(14))
  expect(scrolled).toHaveBeenCalledTimes(1)
  expect(window.localStorage.getItem('godwit.accounts.closed')).toBeNull()
})

test('a model\'s band opens and closes its accounts and keeps its counts either way; this browser remembers, and one button does all', async () => {
  const rows = [acct('g-1'), acct('g-2', { state: 'cooling', recovers_at: LATER, callable: false }), acct('d-1', { models: ['deepseek-v4-pro'], state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true, callable: false })]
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

test('an account a project list names carries whose list, all of them on hover; the others say nothing', async () => {
  const projects = [['alpha', ['n-1', 'n-2']], ['beta', ['n-1']], ['gamma', ['n-1', 'ghost']]].map(([name, accounts]) => ({ name: name as string, source: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts: accounts as string[] }))
  await mount([acct('n-1'), acct('n-2'), acct('n-3')], { config: async () => ({ ...(await first.config()), projects }) })
  const cell = (id: string) => within(document.querySelector('.acct-pool') as HTMLElement).getByRole('link', { name: new RegExp(`^${id}`) })
  await waitFor(() => expect(cell('n-1').querySelector('.acct-cell__tag')?.textContent).toBe('alpha 等 3 个项目的名单'))
  expect(cell('n-2').querySelector('.acct-cell__tag')?.textContent).toBe('alpha 的名单')
  expect(cell('n-3').querySelector('.acct-cell__tag')).toBeNull()
  fireEvent.focus(cell('n-1'))
  const tip = () => [...document.querySelectorAll('.acct-cell__tip')].find((x) => x.textContent?.includes('写进了 alpha、beta、gamma 的账号名单；名单只约束写它的项目，没写名单的项目照样能用这个号'))
  await waitFor(() => expect(tip()).toBeTruthy())
  expect([...(tip()?.querySelectorAll('.mono') ?? [])].map((x) => x.textContent)).toEqual(['n-1', 'alpha', 'beta', 'gamma'])
})

test('a long name stays inside the pool: a model name wraps, a chip is one line of one height whose account name gives way in the middle', () => {
  const read = (file: string) => {
    const css = readFileSync(join(process.cwd(), 'src', file), 'utf8')
    return (sel: string) => css.match(new RegExp(`\\n${sel.replace('.', '\\.')} \\{([^}]*)\\}`))?.[1] ?? ''
  }
  const page = read('pages/accounts/accounts.css')
  expect(page('.acct-prow__name')).toMatch(/overflow-wrap: anywhere/)
  expect(page('.acct-prow__name')).not.toMatch(/ellipsis|nowrap/)
  expect(page('.acct-cell')).toMatch(/height: 30px/)
  expect(page('.acct-cell')).toMatch(/white-space: nowrap/)
  expect(read('components/data/data.css')('.midname__head')).toMatch(/text-overflow: ellipsis/)
  expect(read('components/data/data.css')('.midname__tail')).toMatch(/flex: none/)
})

test('the end of an account name that tells it from its siblings stays whole when the name is cut, in both languages; the chip has its state in few words', async () => {
  const names = ['glm-a', 'glm-reserve-6', 'codex-east-3', 'qwen-local-east-box3', 'minimax-token-team-shared-2', 'someverylongname']
  await mount(names.map((id, i) => acct(id, i === 1 ? { state: 'quota_exhausted', recovers_at: LATER, callable: false } : {})))
  expect(names.map((id) => [...chip(id).querySelectorAll('.midname > span')].map((x) => x.textContent))).toEqual([['glm-a'], ['glm-reserve-', '6'], ['codex-', 'east-3'], ['qwen-local-east-', 'box3'], ['minimax-token-team-', 'shared-2'], ['someverylong', 'name']])
  expect(chip('glm-reserve-6').textContent).toMatch(/^glm-reserve-6额度耗尽 \d\d:\d\d$/)
  act(() => setLang('en'))
  const english = [...document.querySelectorAll('.acct-cell')].map((x) => x.textContent)
  act(() => setLang('zh-CN'))
  expect(english).toContainEqual(expect.stringMatching(/^glm-reserve-6Quota out \d\d:\d\d$/))
})

test('a full page has room for four chips to a row, whatever the ids are; a smaller one lets those that fit share it', () => {
  const read = (file: string) => readFileSync(join(process.cwd(), 'src', file), 'utf8')
  const css = read('pages/accounts/accounts.css')
  const px = (from: string, rule: RegExp): number[] => (from.match(rule) ?? []).slice(1).map(Number)
  const [name, ok, gap, pad] = px(css, /\.acct-prow \{\s*display: grid;\s*grid-template-columns: (\d+)px (\d+)px minmax\(0, 1fr\);\s*column-gap: (\d+)px;\s*padding: 0 (\d+)px/)
  const [least, most, between] = px(css, /\n\.acct-prow__cells \{\s*display: grid;\s*grid-template-columns: repeat\(auto-fill, minmax\((\d+)px, (\d+)px\)\);\s*gap: (\d+)px/)
  const [page] = px(read('styles/tokens.css'), /--container-max: (\d+)px/)
  const [gutter] = px(read('styles/tokens.css'), /min-width: 1440px\) \{\s*:root \{\s*--page-gutter: (\d+)px/)
  expect([least, most]).toEqual([208, 236])
  expect(page - 2 * gutter - 2 - 2 * pad - name - ok - 2 * gap).toBeGreaterThanOrEqual(4 * most + 3 * between)
  expect(css).toMatch(new RegExp(`max-width: ${page - 1}px\\) \\{\\s*\\.acct-prow__cells \\{\\s*grid-template-columns: repeat\\(auto-fill, minmax\\(${least}px, 1fr\\)\\)`))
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
  expect(names.map((id) => within(rowOf(id)).getAllByRole('link')[0].getAttribute('href'))).toEqual(['/admin/accounts/new/detail', '/admin/accounts/New/detail', '/admin/accounts/NEW/detail', '/admin/accounts/by', '/admin/accounts/edit', '/admin/accounts/qwen.backup', '/admin/accounts/12'])
})

const cells = (id: string): (string | null)[] => [...rowOf(id).querySelectorAll('td')].map((c) => c.textContent)
test('a meter with no reading yet is not "no meter": the preset says whether one will come, a custom endpoint has none, and every currency of a balance shows', async () => {
  const money = (currency: string, total: string) => ({ currency, total, granted: '0', topped_up: total })
  await mount([acct('m-wait', { preset: 'glm-coding' }), acct('m-none', { preset: 'openai' }), acct('m-custom'), acct('m-two', { preset: 'deepseek', quota: { windows: [], observed_at: LATER, balances: [money('CNY', '0.10'), money('USD', '-2')] } })])
  await waitFor(() => expect(cells('m-none')[2]).toContain('无额度接口'))
  expect([cells('m-wait')[2], cells('m-custom')[2]]).toEqual(['还没有读数', expect.stringContaining('无额度接口')])
  expect(cells('m-two')[2]).toMatch(/CNY 0\.10.*USD -2/)
})

const day = (over: (a: Awaited<ReturnType<typeof first.events>>) => unknown) => ({ events: async (q: Parameters<typeof first.events>[0]) => over(await first.events(q)) }) as unknown as Partial<AdminApi>

test('a ledger that keeps only part of the day says from when, and not that the numbers are only part of it', async () => {
  await mount([acct('w-1')], day((a) => ({ ...a, window: { ...a.window, clipped: true, requested_from: '2026-12-16T00:00:00.000000000Z' } })))
  expect((await screen.findByText(/^记录始于 /)).closest('.band-limits')?.textContent, 'the moment and nothing about the numbers').toMatch(/^记录始于 [\d\-/: ]+$/)
})

test.each([['starts after it ends', '2099-01-01T00:00:00.000000000Z'], ['starts where it ends', null]])('a span that %s, which the ledger has nothing for, is "no ledger", not an account without events', async (_, from) => {
  await mount([acct('w-1')], day((a) => ({ ...a, window: { ...a.window, from: from ?? a.window.to } })))
  await waitFor(() => expect(cells('w-1')[3]).toBe('这段时间没有账'))
})

test('while the first 24-hour answer is on its way the cell says reading, not that nothing happened', async () => {
  await mount([acct('w-1')], { events: () => new Promise(() => undefined) })
  expect(cells('w-1')[3]).toBe('正在读取')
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

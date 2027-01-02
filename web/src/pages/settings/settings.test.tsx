import '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { act } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { TooltipProvider } from '../../components/ui/tooltip'
import type { AdminApi, StatsQuery } from '../../data/api'
import { injectBackend, type Backend } from '../../data/backend'
import type { Config, Plugins, Reload, Status } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { recover } from '../../data/poll'
import { POLICY_FIELDS, SLOT_ORDER, type PolicyField } from '../../data/views/settings'
import { CONFIG, PLUGINS } from '../../mock/contract/samples'
import { createWorld } from '../../mock/contract/world'
import { zhCN } from '../../i18n/zh-CN'

const LEDGER = zhCN.block.ledger_unavailable
const failure = (code: string, status: number) => ({ code, status })
const zhLabel = (field: PolicyField): string => i18n.getResource('zh-CN', 'settings', `policy.label.${field}`) as string

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('scrollTo', () => undefined)
})
afterEach(() => {
  cleanup()
  injectBackend(null)
  vi.unstubAllGlobals()
})

const serve = (over: Partial<AdminApi> = {}) => {
  const calls: string[] = []
  const queries: StatsQuery[] = []
  const backend: Backend = {
    ...fake,
    ...over,
    status: (o) => (calls.push('status'), (over.status ?? fake.status)(o)),
    config: (o) => (calls.push('config'), (over.config ?? fake.config)(o)),
    callsStats: (q, o) => (calls.push('callsStats'), queries.push(q), (over.callsStats ?? fake.callsStats)(q, o)),
    reload: () => (calls.push('reload'), (over.reload ?? fake.reload)()),
  }
  injectBackend(backend)
  return Object.assign(calls, { queries })
}

const open = async (search: Record<string, string> = {}, { title = '设置', hash }: { title?: string; hash?: string } = {}) => {
  const query = new URLSearchParams(search).toString()
  router.update({ history: createMemoryHistory({ initialEntries: [`/admin/settings${query ? `?${query}` : ''}${hash ? `#${hash}` : ''}`] }) })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider delayDuration={300}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  await router.navigate({ to: '/settings', search, hash })
  await screen.findByRole('heading', { name: title })
}

const withConfig = (patch: Partial<Config>): Partial<AdminApi> => ({ config: async () => ({ ...CONFIG, ...patch }) })
const withStatus = (last: Status['last_reload']): Partial<AdminApi> => ({ status: async () => ({ ...(await fake.status()), last_reload: last }) })
const at = '2026-12-17T07:59:00.123Z'

const matrix = () => screen.findByRole('table', { name: '失败模式对照' })
const param = (table: HTMLElement, name: string) => within(table).getByRole('rowheader', { name }).closest('tr') as HTMLElement
const cells = (table: HTMLElement, name: string) => [...param(table, name).querySelectorAll('td')].map((td) => td.textContent)
const mode = (name: string, table: Partial<Config['policies'][number]['table']>, over: Partial<Config['policies'][number]> = {}): Config['policies'][number] => ({ ...CONFIG.policies[1], name, table: { ...CONFIG.policies[1].table, deadline: null, on_full: null, ...table }, ...over })
const switching = (name: string) => CONFIG.policies.map((p) => (p.name === name ? { ...p, table: { ...p.table, fallback: true } } : p))
const modeCard = async (name: string) => (await screen.findByRole('heading', { level: 3, name })).closest('li') as HTMLElement
const traits = (card: HTMLElement) => Object.fromEntries([...card.querySelectorAll('dl > div')].map((d) => [d.querySelector('dt')?.textContent, d.querySelector('dd')?.textContent]))
const behind = async (el: Element) => {
  fireEvent.click(el)
  const words = (await screen.findByRole('dialog')).textContent
  fireEvent.click(el)
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  return words
}

test('a card for each failure mode: its name, where it comes from, and the four values that tell its character', async () => {
  serve()
  await open()
  const standard = await modeCard('standard')
  expect(screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['standard', 'online', 'experiment', '逐项对照'])
  expect(standard.querySelector('.badge')?.textContent).toBe('内置')
  expect(within(standard).getByText('默认兜底 · 没指定模式时用它')).toBeTruthy()
  expect(traits(standard)).toEqual({ 重试轮数: '3 轮', 没进展时限: '45 秒', 账号满时: '等空位', 后备模型: '可换1 条' })
  const online = await modeCard('online')
  expect(online.querySelector('.badge')?.textContent).toBe('由 standard 派生')
  expect(traits(online)).toEqual({ 重试轮数: '默认', 没进展时限: '5 分钟默认', 账号满时: '满时交回', 后备模型: '默认' })
  expect(traits(await modeCard('experiment'))).toEqual({ 重试轮数: '默认', 没进展时限: '5 分钟默认', 账号满时: '满时交回默认', 后备模型: '默认' })
})

test('the modes side by side: a column per mode, a row for each of the fourteen parameters in two groups, unset ones a quiet word', async () => {
  serve()
  await open()
  const table = await matrix()
  expect(within(table).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(['重试与等待', 'standard', 'online', 'experiment'])
  expect(within(table).getByRole('rowheader', { name: '每种失败怎么处理' })).toBeTruthy()
  expect(POLICY_FIELDS.map((f) => zhLabel(f)).map((name) => param(table, name).tagName)).toEqual(Array(14).fill('TR'))
  expect(cells(table, '重试次数')).toEqual(['6 次', '默认', '不限'])
  expect(cells(table, '重试轮数')).toEqual(['3 轮', '默认', '默认'])
  expect(cells(table, '一轮等待上限')).toEqual(['2 分钟', '默认', '等到没进展时限'])
  expect(cells(table, '没进展时限')).toEqual(['45 秒', '5 分钟默认', '5 分钟默认'])
  expect(cells(table, '截止时间')).toEqual(['10 分钟', '1 分 30 秒', '没有'])
  expect(cells(table, '账号满时')).toEqual(['等空位', '满时交回', '满时交回默认'])
  expect(cells(table, '上游要求退避')).toEqual(['重试 · 不限不计失败', '默认', '默认'])
  expect(cells(table, '连不上上游')[0]).toBe('重试 · 最多 3 次计失败')
  expect(cells(table, '账号失效')[0]).toBe('不重试')
  expect([...param(table, '账号满时').querySelectorAll('.set-said')].map((x) => x.classList.contains('is-default'))).toEqual([false, false, true])
  expect(table.textContent).not.toContain('按调用类型默认')
})

test('behind a short word stand the full wording and the line of the configuration; an unset one names only its key', async () => {
  serve()
  await open()
  const table = await matrix()
  const said = (name: string, column: number) => param(table, name).querySelectorAll('td')[column].querySelector('.set-said') as HTMLElement
  expect(await behind(said('上游要求退避', 0))).toBe('重试，次数不限，不计入失败（不占重试次数）pushback: {retry: true, count: false, max_failures: unlimited}')
  expect(await behind(said('账号满时', 2))).toBe('没写，在账号上排队，被拒就交回on_full')
  expect(await behind(said('后备模型', 1)), 'an unset fallback never switches').toBe('没写，不换模型fallback')
})

test('a parameter’s name says on focus which key it is, what it decides, and what each mode does there in full', async () => {
  serve()
  await open()
  const table = await matrix()
  const name = within(table).getByRole('button', { name: '重试次数' })
  expect(name.tabIndex).toBe(0)
  expect([...table.querySelectorAll('.set-said')].every((x) => (x as HTMLElement).tabIndex === -1), 'the keyboard stops once a row').toBe(true)
  fireEvent.focus(name)
  const tip = await screen.findByRole('tooltip')
  expect(tip.textContent).toContain('retry_budget')
  expect(tip.textContent).toContain('一次调用最多重试几次，只数计入失败的')
  expect(tip.textContent).toContain('standard6 次online没写，按调用类型默认experiment不限')
})

test('the list can be cut to the rows where the modes differ; a line under it says what the others have in common', async () => {
  serve(withConfig({ policies: [mode('a', { retry_budget: 'unlimited', stall: '5m0s' }), mode('b', { retry_budget: 'unlimited', deadline: '90s' })] }))
  await open()
  const table = await matrix()
  const listed = () => within(table).getAllByRole('rowheader').map((th) => th.textContent)
  expect(listed()).toHaveLength(15)
  expect(screen.getByRole('radio', { name: '全部14' }).getAttribute('aria-checked')).toBe('true')
  expect(screen.queryByText(/没列出的/)).toBeNull()
  fireEvent.click(screen.getByRole('radio', { name: '仅看差异1' }))
  expect(listed()).toEqual(['截止时间'])
  expect(screen.getByText('没列出的 13 项，各模式都一样。')).toBeTruthy()
  fireEvent.click(screen.getByRole('radio', { name: '全部14' }))
  expect(listed()).toHaveLength(15)
})

test('a mode that sets nothing does not make every row a difference, and the line under the cut list says so', async () => {
  serve(withConfig({ policies: [mode('experiment', { retry_budget: 'unlimited', stall: '30m' }), mode('online', { retry_budget: 'unlimited', stall: '5m' }), mode('standard', {})] }))
  await open()
  const table = await matrix()
  fireEvent.click(screen.getByRole('radio', { name: '仅看差异1' }))
  expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['没进展时限'])
  expect(cells(table, '没进展时限')).toEqual(['30 分钟', '5 分钟', '5 分钟默认'])
  expect(document.querySelector('.set-matrix__rest')?.textContent).toBe('没列出的 13 项，experiment、online 设得一样；standard 什么都没设，全取默认。')
})

test('there is nothing to choose where every row differs or none does', async () => {
  serve(withConfig({ policies: [mode('only', { stall: '30m' })] }))
  await open()
  await matrix()
  expect(screen.queryByRole('radio')).toBeNull()
})

test('a mode a plugin provides says so, and what it is for where the gateway ships it', async () => {
  serve(withConfig({ policies: [mode('online', {}, { base: null, builtin: false, plugin: 'online' }), mode('mine', {}, { base: null, builtin: false, plugin: 'x/lab' }), mode('late', {}, { builtin: false }), mode('own', {}, { base: null, builtin: false })] }))
  await open()
  const head = async (name: string) => (await modeCard(name)).querySelector('.set-mode__head')?.textContent
  expect([await head('online'), await head('mine'), await head('late'), await head('own')]).toEqual(['online插件提供实时交互 · 快速返回', 'mine由插件 x/lab 提供', 'late由 standard 派生', 'own自定义'])
})

test('the English words: no limit reads "Unlimited", never "at most unlimited times"', async () => {
  await i18n.changeLanguage('en')
  try {
    serve()
    await open({}, { title: 'Settings' })
    const table = await screen.findByRole('table', { name: 'Failure modes side by side' })
    expect(cells(table, 'Retries')).toEqual(['6', 'Default', 'Unlimited'])
    expect(cells(table, 'Asked to back off')[0]).toBe('Retry · unlimitednot counted')
    expect(cells(table, 'Upstream unreachable')[0]).toBe('Retry · up to 3counted')
    expect(table.textContent).not.toMatch(/unlimited times/i)
    expect(await behind(param(table, 'Upstream unreachable').querySelector('.set-said') as HTMLElement)).toBe('Retry, up to 3 times, counted as a failure (uses up a retry)unreached: {retry: true, count: true, max_failures: 3}')
  } finally {
    await i18n.changeLanguage('zh-CN')
  }
})

test('only a mode that says it may switch model lists the models to switch to; the projects that use a mode by default link to their pages; no 24-hour call counts', async () => {
  const projects = ['eval', 'zeta'].map((name) => ({ ...CONFIG.projects[0], name })).concat([{ ...CONFIG.projects[0], name: 'free', policy: null }])
  serve(withConfig({ projects }))
  await open()
  const table = await matrix()
  expect(cells(table, '后备模型')).toEqual(['可换glm-5.3MiniMax-M3', '默认', '默认'])
  const users = async (name: string) => (await modeCard(name)).querySelector('.set-mode__users') as HTMLElement
  expect([(await users('standard')).textContent, (await users('online')).textContent, (await users('experiment')).textContent]).toEqual(['默认用它的项目—', '默认用它的项目—', '默认用它的项目eval、zeta'])
  expect(within(await users('experiment')).getByRole('link', { name: 'eval' }).getAttribute('href')).toContain('/projects/eval')
  expect(screen.queryByText(/过去 24 小时/)).toBeNull()
})

test('a card names three of many projects and the rest on a press', async () => {
  const projects = ['p1', 'p2', 'p3', 'p4', 'p5'].map((name) => ({ ...CONFIG.projects[0], name }))
  serve(withConfig({ projects }))
  await open()
  const card = await modeCard('experiment')
  expect(within(card).getAllByRole('link').map((a) => a.textContent)).toEqual(['p1', 'p2', 'p3'])
  fireEvent.click(within(card).getByRole('button', { name: '还有 2 个' }))
  expect(within(card).getAllByRole('link')).toHaveLength(5)
  expect(within(card).queryByRole('button', { name: /还有/ })).toBeNull()
})

test('a mode that never switches model names no fallback model; more than four lists fold, and the arrow stays with the model it points at', async () => {
  const policies = switching('online').map((p) => (p.name === 'standard' ? { ...p, table: { ...p.table, fallback: false } } : p)).slice(0, 2)
  const models = ['m1', 'm2', 'm3', 'm4', 'm5', 'm6'].map((model) => ({ ...CONFIG.models[0], model }))
  serve(withConfig({ policies, models }))
  await open()
  const table = await matrix()
  expect(cells(table, '后备模型')[0]).toBe('不换')
  expect(within(table).getAllByText(/^m\d$/)).toHaveLength(4)
  const first = table.querySelector('.set-chain') as HTMLElement
  expect([...first.children].map((x) => x.textContent)).toEqual(['m1', 'MiniMax-M3'])
  expect(first.querySelector('.set-chain__to svg')?.getAttribute('aria-label')).toBe('→')
  fireEvent.click(within(table).getByRole('button', { name: '展开其余 2 条' }))
  expect(within(table).getAllByText(/^m\d$/)).toHaveLength(6)
  expect(within(table).queryByRole('button', { name: /展开/ })).toBeNull()
})

test('a mode that may switch model while no model lists another says so', async () => {
  serve(withConfig({ policies: switching('online'), models: [CONFIG.models[1]] }))
  await open()
  expect(traits(await modeCard('online')).后备模型).toBe('可换没有模型写后备名单')
  expect((await matrix()).querySelector('.set-chains')).toBeNull()
})

test('a link to one mode lands on its card and lights up the card and its column; a phone starts there and the select picks another', async () => {
  const landed = vi.fn()
  Element.prototype.scrollIntoView = landed
  try {
    serve()
    await open({}, { hash: 'policy-online' })
    const table = await matrix()
    const card = document.getElementById('policy-online') as HTMLElement
    expect(card).toBe(await modeCard('online'))
    expect(card.classList.contains('is-aimed')).toBe(true)
    expect(document.querySelectorAll('.set-mode.is-aimed')).toHaveLength(1)
    await waitFor(() => expect(landed.mock.contexts).toContain(card))
    const column = (name: string) => within(table).getByRole('columnheader', { name })
    expect(column('online').className).toBe('is-shown is-aimed')
    expect(table.querySelectorAll('.is-aimed').length).toBe(table.querySelectorAll('.is-shown').length)
    fireEvent.change(screen.getByRole('combobox', { name: '看哪种模式' }), { target: { value: 'experiment' } })
    expect([column('standard').className, column('online').className, column('experiment').className]).toEqual(['', 'is-aimed', 'is-shown'])
  } finally {
    Reflect.deleteProperty(Element.prototype, 'scrollIntoView')
  }
})

test('the old section name modes opens the failure modes', async () => {
  serve()
  await open({ section: 'modes' })
  expect(await matrix()).toBeTruthy()
})

test.each([
  ['policies', null],
  ['keys', null],
  ['plugins', null],
  ['gateway', 'config.yaml 和账号目录的改动保存后自动生效。'],
])('the section %s begins with its title alone, unless a change takes effect by itself', async (section, sub) => {
  serve()
  await open({ section })
  await waitFor(() => expect(document.getElementById(`set-${section}`)).toBeTruthy())
  const head = document.getElementById(`set-${section}`)?.parentElement
  expect([head?.children.length, head?.querySelector('p')?.textContent ?? null]).toEqual([sub === null ? 1 : 2, sub])
  expect(screen.queryByText(/点任意一项/)).toBeNull()
})

test('a failed config read fails the failure modes block alone, with a retry', async () => {
  serve({ config: async () => { throw failure('internal_error', 500) } })
  await open()
  expect(await screen.findByText(zhCN.block.gateway)).toBeTruthy()
  expect(screen.getByRole('button', { name: '重试' })).toBeTruthy()
  expect(screen.getByRole('navigation', { name: '设置小节' })).toBeTruthy()
})

test('keys: id, allowed projects, calls over the last 24 hours, and own-upstream-key by the truth table', async () => {
  const calls = serve(withConfig({ keys: [{ id: 'team-a', projects: ['alpha', 'beta'], byok: true, no_project: null, source: 'f', origin: 'config' as const }, { id: 'k-key-off', projects: [], byok: false, no_project: null, source: 'f', origin: 'config' as const }] }))
  await open({ section: 'keys' })
  const row = (await screen.findByText('team-a')).closest('tr') as HTMLElement
  const counted = ((await createWorld().callsStats({ dimension: 'key_id', period: 'last:24h' })).groups ?? []).find((g) => g.key === 'team-a')?.calls
  expect(counted ?? 0).toBeGreaterThan(0)
  await waitFor(() => expect(within(row).getByText(String(counted))).toBeTruthy())
  expect(calls.queries).toEqual([{ dimension: 'key_id', period: 'last:24h' }])
  expect(within(row).getByText('alpha')).toBeTruthy()
  expect(within(row).getByText('beta')).toBeTruthy()
  expect(within(row).getByText('允许')).toBeTruthy()
  const other = screen.getByText('k-key-off').closest('tr') as HTMLElement
  expect(within(other).getByText('0')).toBeTruthy()
  expect(await behind(within(other).getByText('未开启'))).toBe('这把 key 没有开启，网关已经允许')
  expect(within(other).getByText('没有允许报的项目')).toBeTruthy()
  expect(screen.queryByText(/每个调用都要报项目|调用全被拒|只能不报项目/)).toBeNull()
})

test('the keys on a smaller screen leave nothing out: a medium one has the upstream key under the caller’s, a narrow one the projects too, and what stands under it says what it is', async () => {
  const key = (id: string, projects: string[], byok: boolean) => ({ id, projects, byok, no_project: 'reject' as const, source: 'f', origin: 'config' as const })
  const read = async (width: number) => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: width <= Number(query.match(/max-width: (\d+)px/)?.[1]), media: query, addEventListener() {}, removeEventListener() {} }))
    serve({ ...withConfig({ keys: [key('team-a', ['alpha', 'beta'], true), key('k-off', [], false)] }), callsStats: async (q) => ({ ...(await fake.callsStats(q)), groups: [] }) })
    await open({ section: 'keys' })
    const row = (await screen.findByText('team-a')).closest('tr') as HTMLElement
    await waitFor(() => expect(within(row).getByText('0')).toBeTruthy())
    const said = [...screen.getByRole('table').querySelectorAll('tr')].map((tr) => [...tr.children].map((cell) => cell.textContent))
    cleanup()
    return said
  }
  expect(await read(1440)).toEqual([['key ID', '允许报的项目', '过去 24 小时调用', '自带上游 key'], ['team-a', 'alpha、beta', '0', '允许'], ['k-off', '不能报任何项目，调用全被拒', '0', '未开启']])
  expect(await read(1024)).toEqual([['key ID', '允许报的项目', '过去 24 小时调用'], ['team-a自带上游 key允许', 'alpha、beta', '0'], ['k-off自带上游 key未开启', '不能报任何项目，调用全被拒', '0']])
  expect(await read(390)).toEqual([['key ID', '过去 24 小时调用'], ['team-a项目alpha、beta自带上游 key允许', '0'], ['k-off不能报任何项目，调用全被拒自带上游 key未开启', '0']])
})

test('a key that may report no project says what a call without one gets, as the plugin reports it', async () => {
  const key = (id: string, no_project: 'allow' | 'reject' | 'personal' | null) => ({ id, projects: [], byok: false, no_project, source: 'static-keys', origin: 'config' as const })
  serve(withConfig({ keys: [key('k-reject', 'reject'), key('k-allow', 'allow'), key('k-personal', 'personal'), key('k-unsaid', null), { ...key('k-named', 'reject'), projects: ['alpha'] }] }))
  await open({ section: 'keys' })
  const cell = async (id: string) => ((await screen.findByText(id)).closest('tr') as HTMLElement).querySelectorAll('td')[1].textContent
  expect(await cell('k-reject')).toBe('不能报任何项目，调用全被拒')
  expect(await cell('k-allow')).toBe('只能不报项目调用')
  expect(await cell('k-personal')).toBe('只能不报项目调用，记到所有者的个人项目')
  expect(await cell('k-unsaid')).toBe('没有允许报的项目')
  expect(await cell('k-named')).toBe('alpha')
})

test.each([
  ['zh-CN', '不能报任何项目，调用全被拒', '只能不报项目调用', '只能不报项目调用，记到所有者的个人项目'],
  ['en', 'Cannot report any project; every call is refused', 'Only calls that name no project', 'Only calls that name no project, counted in the owner’s personal project'],
])('the %s words of a key that may report no project', (lng, reject, allow, personal) => {
  expect(i18n.getResource(lng, 'settings', 'keys.noneReject')).toBe(reject)
  expect(i18n.getResource(lng, 'settings', 'keys.noneAllow')).toBe(allow)
  expect(i18n.getResource(lng, 'settings', 'keys.nonePersonal')).toBe(personal)
})

test('own upstream key is never on while the gateway does not allow it, and the reason stands behind the state', async () => {
  serve(withConfig({ byok: false, keys: [{ id: 'k1', projects: ['alpha'], byok: true, no_project: null, source: 'f', origin: 'config' as const }] }))
  await open({ section: 'keys' })
  const row = (await screen.findByText('k1')).closest('tr') as HTMLElement
  expect(await behind(within(row).getByText('未开启'))).toBe('网关没有开启，哪把 key 都不能用')
  expect(within(row).queryByText('允许')).toBeNull()
})

test('a ledger error shows in the calls column only; the other columns still render', async () => {
  serve({ callsStats: async () => { throw failure('ledger_unavailable', 503) } })
  await open({ section: 'keys' })
  const row = (await screen.findByText('team-a')).closest('tr') as HTMLElement
  await waitFor(() => expect(within(row).getByText(LEDGER)).toBeTruthy())
  expect(within(row).getByText('alpha')).toBeTruthy()
  expect(within(row).getByText('未开启')).toBeTruthy()
  expect(screen.getAllByText(LEDGER)).toHaveLength(2)
  expect(screen.queryByText(/没有给出 key 名单/)).toBeNull()
})

test('a key list that was not read says why and asks the ledger nothing', async () => {
  const calls = serve(withConfig({ keys: [], keys_listed: false, keys_complete: false, keys_error: 'interface_mismatch' }))
  await open({ section: 'keys' })
  expect(await screen.findByText('提供名单的服务形式不符，读不出 key')).toBeTruthy()
  expect(screen.queryByRole('table')).toBeNull()
  expect(calls).not.toContain('callsStats')
})

test('each reason a key list can be missing has its words', async () => {
  const words = { no_service: '没有鉴权插件提供 key 名单', failed: '读取 key 名单失败，详情见网关日志' } as const
  for (const [error, text] of Object.entries(words)) {
    cleanup()
    serve(withConfig({ keys: [], keys_listed: false, keys_complete: false, keys_error: error as Config['keys_error'] }))
    await open({ section: 'keys' })
    expect(await screen.findByText(text)).toBeTruthy()
  }
})

test('where a plugin gave no key list that is said, over the keys of the others; an empty list is empty', async () => {
  serve(withConfig({ keys_complete: false }))
  await open({ section: 'keys' })
  expect(await screen.findByText('有鉴权插件没有给出 key 名单，下面是其余插件的 key。')).toBeTruthy()
  expect(screen.getByText('team-a')).toBeTruthy()
  cleanup()
  serve(withConfig({ keys: [] }))
  await open({ section: 'keys' })
  expect(await screen.findByText('配置里没有调用方 key')).toBeTruthy()
  expect(screen.queryByText(/没有给出 key 名单/)).toBeNull()
})

const slotLinks = () => screen.getAllByRole('link').filter((a) => a.getAttribute('aria-label')?.startsWith('看 '))

test('the plugins: fourteen slots in the fixed order, the contract name on hover', async () => {
  serve()
  await open({ section: 'plugins' })
  await screen.findByRole('group', { name: '插件槽' })
  expect(slotLinks().map((a) => a.getAttribute('title'))).toEqual([...SLOT_ORDER])
  expect(within(slotLinks()[0] as HTMLElement).getByText('入站协议')).toBeTruthy()
  expect(screen.getByText('旁路')).toBeTruthy()
  expect(screen.getByText('调用经过')).toBeTruthy()
})

test('the plugins slot lists id, builtin and enabled only; a plugin in several slots shows in each; systemone is never listed', async () => {
  const slots: Plugins['slots'] = PLUGINS.slots.map((s) => {
    if (s.slot === 'observer') return { ...s, plugins: [...s.plugins, { id: 'shared/x', builtin: false, enabled: true }, { id: 'typesafe-systemone', builtin: true, enabled: true }] }
    if (s.slot === 'sink') return { ...s, plugins: [...s.plugins, { id: 'shared/x', builtin: false, enabled: false }, { id: 'systemone', builtin: true, enabled: true }] }
    return s
  })
  serve({ plugins: async () => ({ slots }) })
  await open({ section: 'plugins', slot: 'sink' })
  const drawer = await screen.findByRole('dialog')
  expect(within(drawer).getByText('shared/x')).toBeTruthy()
  expect(within(drawer).getByText('没启用')).toBeTruthy()
  expect(within(drawer).getByText('扩展')).toBeTruthy()
  expect(within(drawer).getAllByText('内置').length).toBeGreaterThan(0)
  expect(screen.queryByText(/systemone/)).toBeNull()
  expect(screen.getAllByText('shared/x').length).toBeGreaterThanOrEqual(2)
  expect(within(document.querySelector('main') as HTMLElement).queryByText(/运行|出错|24 小时/)).toBeNull()
})

test('the translate slot name opens the translator slot', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const drawer = await screen.findByRole('dialog')
  expect(within(drawer).getByRole('heading', { name: '协议翻译' })).toBeTruthy()
  expect(within(drawer).getByText('translator')).toBeTruthy()
})

test('the gateway: version, listen address, paths, process start, outbound proxy yes or no, and the two header switches', async () => {
  serve()
  await open({ section: 'gateway' })
  expect(await screen.findByText('dev')).toBeTruthy()
  expect(screen.getByText('127.0.0.1:8080')).toBeTruthy()
  expect(screen.getByText('/etc/godwit/godwit.yaml')).toBeTruthy()
  expect(screen.getByText('/etc/godwit/accounts')).toBeTruthy()
  expect(screen.getByText(/^2026\/12\/16/)).toBeTruthy()
  const proxy = screen.getByText('出站代理').closest('.set-row') as HTMLElement
  expect(within(proxy).getByText('已设置')).toBeTruthy()
  const all = screen.getByText('转发上游的全部响应头').closest('.set-row') as HTMLElement
  expect(within(all).getByText('关')).toBeTruthy()
  const account = screen.getByText('回答带账号头').closest('.set-row') as HTMLElement
  expect(within(account).getByText('关')).toBeTruthy()
})

test('the gateway shows an unset proxy and switched-on headers; a failed status read fails only its rows', async () => {
  serve({ ...withConfig({ proxy_set: false, forward_all_headers: true, expose_account_headers: true }), status: async () => { throw failure('internal_error', 500) } })
  await open({ section: 'gateway' })
  expect(await screen.findByText('没设置')).toBeTruthy()
  expect(screen.getAllByText('开')).toHaveLength(2)
  expect(screen.getByText('127.0.0.1:8080')).toBeTruthy()
  expect((await screen.findAllByText(zhCN.block.gateway)).length).toBeGreaterThan(0)
})

const answer = (over: Partial<Reload>): AdminApi['reload'] => async () => ({ results: [], watch_errors: [], ...over })
const press = async () => fireEvent.click(await screen.findByRole('button', { name: '重新加载配置' }))

test('a reload with no results and no watcher errors says nothing changed, and only then', async () => {
  serve({ reload: answer({}) })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText(/配置和账号都没有变化/)).toBeTruthy()
})

test('a reload shows each source with its result and the reason in words, a line kept; skipped is not success', async () => {
  serve({ reload: answer({ results: [{ source: 'a.yaml', result: 'applied', reason: null }, { source: 'godwit.yaml', result: 'invalid', reason: 'unknown field (line 4)' }, { source: 'b.yaml', result: 'skipped', reason: null }, { source: 'c.yaml', result: 'refused', reason: 'events is invalid' }, { source: 'd.yaml', result: 'failed', reason: 'brand new phrase' }] }) })
  await open({ section: 'gateway' })
  await press()
  const bad = (await screen.findByText('godwit.yaml')).closest('li') as HTMLElement
  expect(within(bad).getByText('无效')).toBeTruthy()
  expect(within(bad).getByText('有不认识的字段 (第 4 行)')).toBeTruthy()
  expect((screen.getByText('c.yaml').closest('li') as HTMLElement).textContent).toContain('events 配置不合法')
  expect((screen.getByText('d.yaml').closest('li') as HTMLElement).textContent).toContain('未知原因：brand new phrase')
  expect((screen.getByText('b.yaml').closest('li') as HTMLElement).textContent).toContain('跳过')
  expect(screen.getByText(/来源结果：/)).toBeTruthy()
  expect(screen.queryByText(/都已生效|个来源已生效|没有变化/)).toBeNull()
})

test('sources without a problem fold once there are more than a few; those with one stay open above them', async () => {
  const applied = ['a.yaml', 'b.yaml', 'c.yaml', 'd.yaml'].map((source) => ({ source, result: 'applied' as const, reason: null }))
  serve({ reload: answer({ results: applied }) })
  await open({ section: 'gateway' })
  await press()
  const all = (await screen.findByText('这 4 个来源')).closest('details') as HTMLDetailsElement
  expect(all.open).toBe(false)
  expect(within(all).getAllByRole('listitem', { hidden: true })).toHaveLength(4)
  cleanup()
  serve({ reload: answer({ results: [...applied, { source: 'godwit.yaml', result: 'invalid', reason: 'YAML syntax error' }] }) })
  await open({ section: 'gateway' })
  await press()
  const rest = (await screen.findByText('另外 4 个来源没有出错')).closest('details') as HTMLDetailsElement
  expect(rest.open).toBe(false)
  expect(rest.contains(screen.getByText('godwit.yaml'))).toBe(false)
  expect(screen.getByText(/^刚才重新加载，来源结果：已生效 4，无效 1$/).parentElement?.className).toContain('is-bad')
})

test('a reload where every source applied says so', async () => {
  serve({ reload: answer({ results: [{ source: 'a.yaml', result: 'applied', reason: null }] }) })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText(/1 个来源已生效/)).toBeTruthy()
})

test('watcher errors are never shown as success or as nothing changed, with or without results', async () => {
  serve({ reload: answer({ watch_errors: ['watch failed: too many open files'] }) })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText('watch failed: too many open files')).toBeTruthy()
  expect(screen.getByText(/监视器报了 1 个错误/)).toBeTruthy()
  expect(screen.queryByText(/没有变化|已生效/)).toBeNull()
})

test.each([
  ['reload_unavailable', 503, /网关现在不能重新加载/],
  ['reload_timeout', 504, /重新加载超时/],
  ['network_error', 0, /没有收到网关的完整回答/],
])('a reload that gets %s ends as an unknown result with a check button, sent once', async (code, status, words) => {
  const reload = vi.fn(async () => { throw failure(code, status) })
  const calls = serve({ reload })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText('网关没有确认是否已生效')).toBeTruthy()
  expect(screen.getByText(words)).toBeTruthy()
  expect(screen.queryByText(/个来源已生效|没有变化/)).toBeNull()
  const before = calls.filter((c) => c === 'status').length
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(calls.filter((c) => c === 'status').length).toBeGreaterThan(before))
  expect(reload).toHaveBeenCalledTimes(1)
})

test('a reload that breaks off without any error object is the unknown result too', async () => {
  serve({ reload: async () => { throw new TypeError('offline') } })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText('网关没有确认是否已生效')).toBeTruthy()
})

test('a reload invalidates what it can change: config, plugins and status are read again', async () => {
  const calls = serve({ reload: answer({}) })
  await open({ section: 'gateway' })
  await waitFor(() => expect(calls).toContain('config'))
  const status = calls.filter((c) => c === 'status').length
  await press()
  await waitFor(() => expect(calls.filter((c) => c === 'status').length).toBeGreaterThan(status))
})

test('the latest reload the gateway kept is shown on arrival, with a dot on the gateway section when a source was not applied', async () => {
  serve(withStatus({ results: [{ source: 'godwit.yaml', result: 'invalid', reason: 'proxy is invalid' }], watch_errors: [], at }))
  await open({ section: 'gateway' })
  expect(await screen.findByText(/^最近一次 2026\/12\/17/)).toBeTruthy()
  expect(screen.getByText('proxy 不合法')).toBeTruthy()
  expect(screen.getByRole('img', { name: '最近一次重新加载有来源没有生效' })).toBeTruthy()
})

test('no dot when the latest reload was clean; a gateway that never reloaded says so', async () => {
  serve(withStatus({ results: [{ source: 'godwit.yaml', result: 'applied', reason: null }], watch_errors: [], at }))
  await open({ section: 'gateway' })
  await screen.findByText(/^最近一次 2026\/12\/17.*1 个来源已生效$/)
  expect(screen.queryByRole('img', { name: '最近一次重新加载有来源没有生效' })).toBeNull()
  cleanup()
  serve(withStatus(null))
  await open({ section: 'gateway' })
  expect(await screen.findByText('尚未请求重新加载')).toBeTruthy()
})

test('the latest reload stays when a later status read fails, under the words of that failure', async () => {
  let failing = false
  const kept = withStatus({ results: [{ source: 'godwit.yaml', result: 'applied', reason: null }], watch_errors: [], at })
  serve({ status: async (o) => (failing ? Promise.reject(failure('internal', 500)) : (kept.status as NonNullable<AdminApi['status']>)(o)) })
  await open({ section: 'gateway' })
  const card = (await screen.findByText(/^最近一次 2026/)).closest('section') as HTMLElement
  expect(card.querySelector('.panel__body > .empty-line')).toBeNull()
  failing = true
  await act(() => recover())
  await waitFor(() => expect(card.querySelector('.panel__body > .empty-line')?.textContent).toContain('网关暂时不可用'))
  expect(within(card).getByText(/^最近一次 2026/)).toBeTruthy()
})

test('while neither the status nor the configuration has answered, the panel of the gateway says so once', async () => {
  serve({ status: () => new Promise(() => undefined), config: () => new Promise(() => undefined) })
  await open({ section: 'gateway' })
  const card = screen.getByRole('heading', { name: '这台网关' }).closest('section') as HTMLElement
  expect(within(card).getAllByText('正在读取')).toHaveLength(1)
})

test('a path is whole to read and to copy, and breaks only after a slash', async () => {
  serve()
  await open({ section: 'gateway' })
  const row = (await screen.findByText('账号目录')).closest('.set-row') as HTMLElement
  const path = row.querySelector('.mono') as HTMLElement
  expect(path.textContent).toBe(path.title)
  expect(path.innerHTML).toBe('/etc/<wbr>godwit/<wbr>accounts<wbr>')
})

test('opening a slot leaves the page where it is scrolled', async () => {
  const scrolled = vi.fn()
  vi.stubGlobal('scrollTo', scrolled)
  serve()
  await open({ section: 'plugins' })
  const link = await screen.findByRole('link', { name: /看 协议翻译 的插件/ })
  scrolled.mockClear()
  fireEvent.click(link)
  await screen.findByRole('dialog', { name: '协议翻译' })
  await act(() => new Promise((r) => setTimeout(r, 50)))
  expect(scrolled).not.toHaveBeenCalled()
})

test('a watcher error on the latest reload alone raises the dot', async () => {
  serve(withStatus({ results: [], watch_errors: ['x'], at }))
  await open({ section: 'gateway' })
  expect(await screen.findByRole('img', { name: '最近一次重新加载有来源没有生效' })).toBeTruthy()
  expect(screen.queryByText(/没有变化/)).toBeNull()
})

test('the settings page shows nothing of events', async () => {
  serve()
  for (const section of ['policies', 'keys', 'plugins', 'gateway']) {
    cleanup()
    await open({ section })
    await screen.findByRole('navigation', { name: '设置小节' })
    expect(screen.queryByText(/事件|events/i)).toBeNull()
  }
})

test('a reload whose sources are only applied and skipped is not a success: both results are listed, no success sentence is written', async () => {
  serve({ reload: answer({ results: [{ source: 'a.yaml', result: 'applied', reason: null }, { source: 'b.yaml', result: 'skipped', reason: null }] }) })
  await open({ section: 'gateway' })
  await press()
  expect(await screen.findByText(/来源结果：/)).toBeTruthy()
  expect((screen.getByText('a.yaml').closest('li') as HTMLElement).textContent).toContain('已生效')
  expect((screen.getByText('b.yaml').closest('li') as HTMLElement).textContent).toContain('跳过')
  expect(screen.queryByText(/都已生效|个来源已生效|没有变化/)).toBeNull()
})

test('keys: a ledger that keeps only part of the day says from when; a span it has nothing for is "no ledger", never zero calls', async () => {
  const keys = [{ id: 'team-a', projects: ['alpha'], byok: true, no_project: null, source: 'f', origin: 'config' as const }]
  serve({ ...withConfig({ keys }), callsStats: async (q) => { const a = await fake.callsStats(q); return { ...a, window: { ...a.window, clipped: true }, groups: [] } } })
  await open({ section: 'keys' })
  expect((await screen.findByText(/^调用数统计始于 /)).closest('[role]')?.getAttribute('role'), 'a fact about the ledger, no alarm').toBe('note')
  cleanup()
  injectBackend(null)
  serve({ ...withConfig({ keys }), callsStats: async (q) => { const a = await fake.callsStats(q); return { ...a, window: { ...a.window, from: a.window.to }, groups: [] } } })
  await open({ section: 'keys' })
  const row = (await screen.findByText('team-a')).closest('tr') as HTMLElement
  await waitFor(() => expect(within(row).getByText('这段时间没有账')).toBeTruthy())
  expect(within(row).queryByText('0')).toBeNull()
})

const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const slotPanel = () => screen.queryByRole('dialog', { name: /./ })
const slotNow = () => (router.state.location.search as { slot?: string }).slot
const key = (k: string, mod: KeyboardEventInit = {}) => fireEvent.keyDown(document.activeElement ?? document.body, { key: k, ...mod })
const outside = (el: Element) => {
  fireEvent.pointerDown(el, { button: 0, pointerType: 'mouse' })
  fireEvent.click(el)
}
const slotLink = (slot: string) => document.querySelector(`[data-slot="${slot}"]`) as HTMLElement

test('the slot panel is a non-modal dialog rendered inside the plugins grid; the list behind it stays readable and clickable', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const panel = await screen.findByRole('dialog', { name: '协议翻译' })
  expect(panel.getAttribute('aria-modal')).toBeNull()
  expect(document.querySelector('.set-plugins')?.contains(panel)).toBe(true)
  expect(panel.parentElement).not.toBe(document.body)
  const list = screen.getByRole('group', { name: '插件槽' })
  expect(list.closest('[aria-hidden]')).toBeNull()
  expect(within(list).getAllByRole('link').length).toBeGreaterThan(0)
  expect(document.body.style.pointerEvents).not.toBe('none')
})

test('a press on another slot swaps the content of the same panel, and the focus moving to it does not close it', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const panel = await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  const other = slotLink('observer')
  outside(other)
  await waitFor(() => expect(slotNow()).toBe('observer'))
  expect(panel.isConnected).toBe(true)
  expect(screen.queryByRole('dialog', { name: '协议翻译' })).toBeNull()
  expect(panel.querySelector('h3.sheet__title')?.textContent).not.toBe('协议翻译')
  act(() => other.focus())
  await tick()
  expect(panel.isConnected).toBe(true)
  expect(slotNow()).toBe('observer')
})

test('opening puts focus on the panel and no hint is shown; Esc, the close button, or Esc with focus on the page close it and focus goes back to the slot link', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const panel = await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  expect(document.activeElement).toBe(panel)
  expect(document.querySelector('.tip')).toBeNull()
  key('Escape')
  await waitFor(() => expect(slotPanel()).toBeNull())
  expect(slotNow()).toBeUndefined()
  expect(document.activeElement).toBe(slotLink('translator'))
  cleanup()
  injectBackend(null)

  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  fireEvent.click(screen.getByRole('button', { name: '关闭' }))
  await waitFor(() => expect(slotPanel()).toBeNull())
  expect(slotNow()).toBeUndefined()
  expect(document.activeElement).toBe(slotLink('translator'))
  cleanup()
  injectBackend(null)

  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  ;(document.activeElement as HTMLElement).blur()
  fireEvent.keyDown(document.body, { key: 'Escape' })
  await waitFor(() => expect(slotPanel()).toBeNull())
})

test('a press on the page outside the list closes the panel and leaves focus where it was; a press on the top navigation link goes to its page and is not overwritten by the close', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  const head = screen.getByRole('heading', { name: '插件' })
  outside(head)
  await waitFor(() => expect(slotPanel()).toBeNull())
  expect(slotNow()).toBeUndefined()
  expect(document.activeElement).not.toBe(slotLink('translator'))
  cleanup()
  injectBackend(null)

  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  const calls = within(document.querySelector('nav.rail__nav') as HTMLElement).getByRole('link', { name: '调用记录' })
  outside(calls)
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls'))
  await tick()
  expect(router.state.location.pathname).toBe('/calls')
})

test('the panel title and description are what the dialog is named and described by, and the page no longer sets its own title id', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const panel = await screen.findByRole('dialog', { name: '协议翻译' })
  expect(document.getElementById(panel.getAttribute('aria-labelledby') ?? '')?.className).toBe('sheet__title')
  expect(document.getElementById(panel.getAttribute('aria-describedby') ?? '')?.className).toBe('sheet__sub')
  expect(document.getElementById('set-slot-title')).toBeNull()
})

test('the command palette over the panel: the panel stays, Esc closes only the palette', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  const panel = await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  key('k', { ctrlKey: true })
  await waitFor(() => expect(document.querySelector('.cmd')).not.toBeNull())
  await tick()
  expect(panel.isConnected).toBe(true)
  key('Escape')
  await waitFor(() => expect(document.querySelector('.cmd')).toBeNull())
  await tick()
  expect(panel.isConnected).toBe(true)
  expect(slotNow()).toBe('translator')
})

test('a press on the section link of the page that closes the panel by the address leaves focus where the user pressed', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  const here = within(document.querySelector('nav.set-nav') as HTMLElement).getByRole('link', { name: '插件' })
  act(() => here.focus())
  outside(here)
  await waitFor(() => expect(slotPanel()).toBeNull())
  await tick()
  expect(slotNow()).toBeUndefined()
  expect(document.activeElement).toBe(here)
})

test('the same by the keyboard, where the link is activated by a click with no press before it', async () => {
  serve()
  await open({ section: 'plugins', slot: 'translate' })
  await screen.findByRole('dialog', { name: '协议翻译' })
  await tick()
  const here = within(document.querySelector('nav.set-nav') as HTMLElement).getByRole('link', { name: '插件' })
  act(() => here.focus())
  fireEvent.click(here)
  await waitFor(() => expect(slotPanel()).toBeNull())
  await tick()
  expect(slotNow()).toBeUndefined()
  expect(document.activeElement).toBe(here)
})

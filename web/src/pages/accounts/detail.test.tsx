import { setLang } from '../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import { closeCodexLogin } from '../../components/data/loginHost'
import { TooltipProvider } from '../../components/ui/tooltip'
import type { AdminApi } from '../../data/api'
import { injectBackend } from '../../data/backend'
import type { AccountDetailView, Discovery, PresetView, StatsGroup } from '../../data/contract'
import { backend as fake } from '../../data/fake'
import { recover } from '../../data/poll'
import { firstBucketStart, nineOf } from '../../data/views/stats'
import { createWorld } from '../../mock/contract/world'

const first = createWorld()
const base: AccountDetailView = await first.account('glm-main')
const stats0 = await first.callsStats({ dimension: 'account' })
const metrics = stats0.total
const WINDOW = { ...stats0.window, from: '2026-12-16T03:04:05.123456789Z', to: '2026-12-17T03:04:05.123456789Z' }
const preset = (await first.presets()).presets.find((p) => p.id === 'deepseek') as PresetView
const LATER = '2026-12-17T10:00:00Z'
const fail = (code: string, status: number) => ({ code, status })
const seen: Record<string, unknown[]> = {}
const asked = (name: string): unknown[] => seen[name] ?? []
const spy = <T extends object>(api: T): T => Object.fromEntries(Object.entries(api).map(([k, f]) => [k, typeof f === 'function' ? (...a: unknown[]) => ((seen[k] ??= []).push(a[0]), f(...a)) : f])) as T
const gone = (id: string, o: Partial<AccountDetailView> = {}): AccountDetailView => ({
  ...base, id, models: ['glm-5.3', 'glm-air'], discovery: null, quota: null, preset: null, state: 'normal', state_reason: null, recovers_at: null,
  needs_person: false, credential_locked: false, can_restore_quota: false, file: { adapter: 'openai-compat' }, file_status: 'current', ...o,
})

let shown = false
async function mount(path: string, over: Partial<AdminApi> = {}, detail: Partial<AccountDetailView> = {}) {
  injectBackend({ ...fake, ...spy({ ...first, account: async (id: string) => gone(id, detail), ...over }), probeSession: fake.probeSession, confirmSession: fake.confirmSession })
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

const loaded = () => screen.findByText('预设与适配器', { selector: 'dt' })
const fact = async (label: string) => (await screen.findByText(label, { selector: 'dt' })).nextElementSibling?.textContent ?? null
const tableRows = () => [...document.querySelectorAll('.table tbody tr')].map((r) => [...r.querySelectorAll('td')].map((c) => c.textContent))
const group = (key: string | null, o: Partial<StatsGroup> = {}): StatsGroup => ({ ...metrics, key, buckets: [], ...o })
const stats = (groups: () => StatsGroup[], window = WINDOW): Partial<AdminApi> => ({ callsStats: async (q) => ({ ...(await first.callsStats(q)), window, groups: groups() }) })
const HOUR = 3_600_000
const hourly = (n: number, k: number) => {
  const at = firstBucketStart(Date.parse(WINDOW.from), HOUR) + k * HOUR
  return { from: nineOf(at), to: nineOf(at + HOUR), calls: n, segments: metrics.segments, cost_micros: null, list_cost_micros: null }
}

test('a deep link with an empty cache loads and states the facts, the proxy as yes or no only', async () => {
  await mount('/accounts/glm-a', {}, { preset: 'glm-coding', limits: { ...base.limits, max_concurrency: 6, max_rpm: 120 }, admission: { active: 3, queued: 0 }, weight: 2, priority: 5, proxy_set: true })
  expect([await fact('模型'), await fact('预设与适配器'), await fact('并发上限'), await fact('每分钟请求上限'), await fact('权重'), await fact('优先级'), await fact('走代理')]).toEqual(['glm-5.3, glm-air', 'GLM Coding Planglm-coding · openai-compat', '6在途 3', '120', '2', '5', '是'])
  expect(screen.getByRole('link', { name: '编辑' }).getAttribute('href')).toBe('/admin/accounts/glm-a/edit')
  await leave()
  await mount('/accounts/glm-a', {}, { limits: { ...base.limits, max_concurrency: 2 }, admission: { active: 2, queued: 1 } })
  expect(await fact('并发上限')).toBe('2在途 2 · 排 1')
})

test('a healthy account is named by its preset without the presets being asked for; an ID with no name stands for itself, once', async () => {
  const cell = async () => ((await screen.findByText('预设与适配器', { selector: 'dt' })).nextElementSibling as HTMLElement).querySelector('.acct-two') as HTMLElement
  const parts = (el: HTMLElement) => [...el.children].map((x) => x.textContent)
  await mount('/accounts/glm-a', {}, { preset: 'qwen-cn', adapter: 'openai-compat' })
  expect(parts(await cell())).toEqual(['Qwen 国内', 'qwen-cn · openai-compat'])
  expect(document.querySelector('.acct-dtitle__preset')?.textContent).toBe('Qwen 国内')
  await leave()
  await mount('/accounts/login-a', {}, { preset: 'codex', adapter: 'codex' })
  expect(parts(await cell())).toEqual(['ChatGPT Codex', 'codex'])
  await leave()
  await mount('/accounts/own-a', {}, { preset: 'house-plan', adapter: 'openai-compat' })
  expect(parts(await cell())).toEqual(['house-plan', 'openai-compat'])
  expect(document.querySelector('.acct-dtitle__preset .mono')?.textContent).toBe('house-plan')
  await leave()
  await mount('/accounts/bare-a', {}, { preset: null, adapter: 'anthropic' })
  expect(parts(await cell())).toEqual(['自定义端点', 'anthropic'])
  expect(asked('presets')).toEqual([])
})

test('an ID that reads as the add page opens its own detail under /detail, with the ID kept', async () => {
  await mount('/accounts/New/detail')
  await loaded()
  expect(asked('account')).toEqual(['New'])
  expect(screen.getAllByText('New').length).toBeGreaterThan(0)
})

test('every request after the first 24-hour answer uses its window; the ten busiest projects (not the first ten by name), each by its account group, at most three at once', async () => {
  let running = 0
  let peak = 0
  const names = Array.from({ length: 12 }, (_, i) => `p${String(i + 1).padStart(2, '0')}`)
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW }
      if (q.dimension === 'account' && q.project === undefined) return { ...answer, groups: [group('glm-a', { calls: 40, buckets: [hourly(3, 0), hourly(5, 1)] })] }
      if (q.dimension === 'project') return { ...answer, groups: [group(null), ...names.map((n) => group(n, { calls: n === 'p12' ? 50 : n === 'p11' ? 40 : 1, attempts: 3, failed_attempts: 1 }))] }
      peak = Math.max(peak, ++running)
      await new Promise((r) => setTimeout(r, 30))
      running--
      return { ...answer, groups: q.project === 'p02' ? [] : [group('glm-a', { calls: 1, attempts: 2, failed_attempts: 0 })] }
    },
  })
  expect((await screen.findByRole('heading', { name: '前 10 个项目' })).closest('section')?.textContent).not.toMatch(/取数时刻|只列/)
  await waitFor(() => expect(screen.queryAllByText('正在读取')).toHaveLength(0))
  const busiest = ['p12', 'p11', ...names.slice(0, 8)]
  await waitFor(() => expect(tableRows()).toEqual(busiest.map((n) => (n === 'p02' ? [n, '1', '—', '—'] : [n, n === 'p12' ? '50' : n === 'p11' ? '40' : '1', '2', '0']))))
  expect(screen.getByRole('group', { name: '24 小时调用 8 次' })).toBeTruthy()
  expect(peak).toBe(3)
  const sent = asked('callsStats') as Record<string, unknown>[]
  expect(sent).toHaveLength(12)
  expect(sent[0]).toEqual({ dimension: 'account', period: 'last:24h' })
  expect(sent[1]).toEqual({ account: 'glm-a', dimension: 'project', start_time: WINDOW.from, end_time: WINDOW.to })
  for (const q of sent.slice(2)) expect(q).toMatchObject({ dimension: 'account', start_time: WINDOW.from, end_time: WINDOW.to })
  expect(sent.slice(2).map((q) => (q as { project: string }).project).sort()).toEqual([...busiest].sort())
  for (const q of sent.slice(1)) expect(q).not.toHaveProperty('period')
})

test('an empty first window sends nothing more; the failures tab asks for this account and window', async () => {
  await mount('/accounts/glm-a', stats(() => [], { ...WINDOW, from: WINDOW.to }))
  expect(await screen.findAllByText('这段时间没有账')).toHaveLength(2)
  expect([asked('callsStats').length, asked('calls').length]).toEqual([1, 0])
  await leave()
  await mount('/accounts/glm-a?tab=failures', stats(() => []))
  await screen.findByText('这段时间没有含失败尝试的调用')
  expect(screen.queryByText('含失败尝试的调用')).toBeNull()
  fireEvent.click(within(screen.getByRole('heading', { name: '最近失败' })).getByRole('button'))
  expect(screen.getByText('含失败尝试的调用').closest('.tip')).toBeTruthy()
  expect(screen.queryByText(/7 天/)).toBeNull()
  expect(asked('calls')).toEqual([{ account: 'glm-a', failed: true, sort_by: 'start', order: 'desc', limit: 20, start_time: WINDOW.from, end_time: WINDOW.to }])
})

test('a failure row names its call and its project as links to their pages', async () => {
  const listed = await first.calls({ limit: 1 })
  const row = { ...listed.rows[0], project: 'swe-eval' }
  await mount('/accounts/glm-a?tab=failures', { ...stats(() => []), calls: async () => ({ ...listed, rows: [row], total: 1 }) })
  const call = await screen.findByRole('link', { name: row.id })
  expect(call.getAttribute('href')).toBe(`/admin/calls/${row.id}?process=${encodeURIComponent(row.process_start)}`)
  expect(screen.getByRole('link', { name: 'swe-eval' }).getAttribute('href')).toBe('/admin/projects/swe-eval?period=24h')
})

test('on a phone a failure is two cells and says all that the six columns do: when, which call and whose it was; then what went wrong over the model', async () => {
  const listed = await first.calls({ limit: 1 })
  const at = { model: 'glm-5.3', category: 'transient' as const, at: listed.rows[0].started_at }
  const rows = [
    { ...listed.rows[0], id: '1790000000001', project: 'swe-eval', model: 'glm-5.3', last_failure: { ...at, account: 'glm-a', status: 429, marks: ['pushback' as const] } },
    { ...listed.rows[0], id: '1790000000002', project: 'swe-eval', model: null, last_failure: { ...at, account: 'glm-a', status: null, marks: ['unreached' as const] } },
  ]
  const read = async () => {
    await mount('/accounts/glm-a?tab=failures', { ...stats(() => []), calls: async () => ({ ...listed, rows, total: 2 }) })
    await screen.findByRole('link', { name: '1790000000001' })
    const said = [...document.querySelectorAll('table tr')].map((tr) => [...tr.children].map((cell) => cell.textContent?.trim()))
    await leave()
    return said
  }
  const [heads, one, two] = await read()
  expect(heads).toEqual(['时间', '调用 ID', '项目', '模型', '上游状态', '失败类别'])
  expect([one.slice(1), two.slice(1)]).toEqual([['1790000000001', 'swe-eval', 'glm-5.3', '429', '被限流'], ['1790000000002', 'swe-eval', '—', '—', '连不上上游']])
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 767px)', media: query, addEventListener() {}, removeEventListener() {} }))
  expect(await read()).toEqual([['时间', '失败类别'], [`${one[0]}1790000000001swe-eval`, '429 被限流glm-5.3'], [`${two[0]}1790000000002swe-eval`, '连不上上游—']])
})

test('a project of the overview table opens its page over the same 24 hours the table counts, wherever this page was opened from', async () => {
  await mount('/accounts/glm-a?period=7d', stats(() => [group('swe-eval', { calls: 4 }), group('none', { calls: 1 })]))
  expect((await screen.findByRole('link', { name: 'swe-eval' })).getAttribute('href')).toBe('/admin/projects/swe-eval?period=24h')
  expect(screen.getByRole('link', { name: '未报项目' }).getAttribute('href')).toBe('/admin/calls?period=24h&project=none')
})

test.each([
  ['cooling', { state: 'cooling', recovers_at: LATER }, '解除冷却'],
  ['quota_exhausted that can be restored', { state: 'quota_exhausted', recovers_at: LATER, can_restore_quota: true }, '恢复额度'],
  ['quota_exhausted that cannot', { state: 'quota_exhausted', recovers_at: LATER }, null],
  ['breaker_open', { state: 'breaker_open', recovers_at: LATER }, null],
  ['half_open', { state: 'half_open' }, null],
  ['quota_tight', { state: 'quota_tight', state_reason: 'quota_tight' }, null],
  ['normal', {}, null],
] as const)('the operator button is only for a cooling or a restorable used-up quota: %s', async (_, o, button) => {
  await mount('/accounts/op-1', {}, o)
  await loaded()
  expect(['解除冷却', '恢复额度'].filter((n) => screen.queryByRole('button', { name: n }))).toEqual(button === null ? [] : [button])
})

test('a write marks the account and its events stale: the cooldown clears, the bar stays as it was and the band\'s list writes the end the events now give', async () => {
  let state: AccountDetailView['state'] = 'cooling'
  const answer = await first.events({})
  const events = async () => {
    const to = Date.parse(WINDOW.to)
    const span = { account: 'op-1', channel: 'cooldown' as const, started_at: new Date(to - 1_800_000).toISOString(), ended_at: state === 'cooling' ? null : new Date(to + 300_000).toISOString() }
    const event = { ...answer.events[0], kind: 'rate_limited' as const, accounts: ['op-1'], account_spans: [span], started_at: span.started_at, ended_at: span.ended_at, recovery: state === 'cooling' ? ('open' as const) : ('over' as const) }
    return { ...answer, total: 1, events: [event] }
  }
  await mount('/accounts/op-1', {
    ...stats(() => []),
    account: async (id) => gone(id, { state, recovers_at: state === 'cooling' ? LATER : null }),
    clearCooldown: async ({ account }) => ((state = 'normal'), { account, cleared: { account_cooldown: true, model_cooldowns: 0 }, remaining: { credential_locked: false, breaker: 'closed', breaker_open_until: null } }),
    events,
  })
  const band = await screen.findByRole('button', { name: 'op-1 过去 24 小时：冷却 1 段' })
  const bar = () => [...band.querySelectorAll('.band__hour')].map((hour) => hour.className)
  const before = bar()
  expect(before.at(-1)).toBe('band__hour band__hour--cooldown')
  fireEvent.click(band)
  expect((await screen.findByRole('dialog')).textContent).toContain('还没结束')
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(asked('events')).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: '解除冷却' }))
  await waitFor(() => expect(asked('account')).toHaveLength(2))
  await waitFor(() => expect(asked('events')).toHaveLength(2))
  await waitFor(() => expect(screen.queryByRole('button', { name: '解除冷却' })).toBeNull())
  expect(asked('clearCooldown')).toEqual([{ account: 'op-1' }])
  expect(bar()).toEqual(before)
  fireEvent.click(screen.getByRole('button', { name: 'op-1 过去 24 小时：冷却 1 段' }))
  const list = await screen.findByRole('dialog')
  expect(list.textContent).not.toContain('还没结束')
  expect(list.querySelectorAll('.band-list__when .when')).toHaveLength(2)
})

const needing = { state: 'low_balance', state_reason: 'balance_low', needs_person: true, callable: false, preset: 'deepseek' } as const
const withUrl = (top_up_url: string | null): Partial<AdminApi> => ({ presets: async () => ({ presets: [{ ...preset, top_up_url }] }) })

test('top-up is an external link only for an http or https address, and it opens a new tab without opener', async () => {
  for (const url of ['https://pay.example/top', 'http://pay.example/top']) {
    await mount('/accounts/low-1', withUrl(url), needing)
    const link = await screen.findByRole('link', { name: '去充值' })
    expect([link.getAttribute('href'), link.getAttribute('target'), link.getAttribute('rel')]).toEqual([url, '_blank', 'noopener noreferrer'])
    await leave()
  }
  for (const url of ['javascript:alert(1)', 'ftp://pay.example/top', 'data:text/html,x', '//pay.example/top', null]) {
    await mount('/accounts/low-1', withUrl(url), needing)
    await loaded()
    await waitFor(() => expect(asked('presets')).toHaveLength(1))
    expect(screen.queryByRole('link', { name: '去充值' })).toBeNull()
    expect(document.querySelector('a[href^="javascript"], a[href^="ftp"], a[href^="data"], a[target="_blank"]')).toBeNull()
    expect(screen.getAllByRole('link', { name: '编辑' }).length).toBeGreaterThan(0)
    await leave()
  }
})

test('a cooling account that needs a person gets the manual entry as its one button, the lock of a Codex account a sign-in again', async () => {
  await mount('/accounts/cool-1', withUrl('https://pay.example/top'), { ...needing, state: 'cooling', recovers_at: LATER })
  expect((await screen.findByRole('link', { name: '去充值' })).getAttribute('href')).toBe('https://pay.example/top')
  await leave()
  await mount('/accounts/cx-1', {}, { adapter: 'codex', preset: 'codex', state: 'locked', state_reason: 'credential_locked', needs_person: true, credential_locked: true })
  fireEvent.click(await screen.findByRole('button', { name: '重新登录' }))
  expect(await screen.findByRole('dialog', { name: '重新登录 cx-1' })).toBeTruthy()
  act(() => closeCodexLogin())
})

const discovery = (o: Partial<Discovery>): Discovery => ({ models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null, ...o })

test.each([
  ['an account that cannot list models', null, '这类账号不能列出模型', false],
  ['one never fetched', discovery({}), '还没有拉取过', true],
  ['a good list with a later failure', discovery({ models: ['a', 'b'], fetched_at: LATER, last_error: 'timeout' }), '2 个模型', true],
  ['a failure and no list', discovery({ last_error: 'http_status', last_error_status: 503 }), '最近一次失败：上游回了状态 503', true],
] as const)('the discovery block tells apart: %s', async (_, d, text, button) => {
  await mount('/accounts/d-1', {}, { discovery: d })
  expect((await screen.findAllByText(text, { exact: false })).length).toBeGreaterThan(0)
  expect(!!screen.queryByRole('button', { name: '刷新模型' })).toBe(button)
  if (d?.models && d.last_error) expect(screen.getByText('最近一次失败：上游超时')).toBeTruthy()
})

test('memory storage says discovery restarts; a refused refresh reads the account again and keeps the good list', async () => {
  const good = discovery({ models: ['m-1', 'm-2'], fetched_at: LATER })
  let now = good
  await mount('/accounts/d-1', {
    accounts: async () => ({ ...(await first.accounts()), discovery_storage: 'memory' }),
    account: async (id) => gone(id, { discovery: now }),
    refreshModels: async () => {
      now = { ...good, last_error: 'connection' }
      throw fail('discovery_in_progress', 409)
    },
  })
  fireEvent.click(await screen.findByRole('button', { name: /自动发现/ }))
  expect(screen.getByText('重启后重新发现').closest('.tip')).toBeTruthy()
  fireEvent.click(await screen.findByRole('button', { name: '刷新模型' }))
  await waitFor(() => expect(asked('account')).toHaveLength(2))
  expect(await screen.findByText('最近一次失败：连不上上游')).toBeTruthy()
  expect(screen.getByText('2 个模型', { exact: false })).toBeTruthy()
  expect(['m-1', 'm-2'].map((m) => screen.getByText(m, { selector: '.acct-models .mono' }).textContent)).toEqual(['m-1', 'm-2'])
})

test.each([
  ['settings is null', { settings: null }, '未配置'],
  ['settings is missing', {}, '未配置'],
  ['settings is {}', { settings: {} }, '空配置'],
] as const)('the config tab: %s reads "%s" apart from the others, and credential and proxy never show', async (_, file, word) => {
  await mount('/accounts/f-1?tab=config', { config: async () => ({ ...(await first.config()), accounts_dir: '/srv/acc/' }) }, { file: { adapter: 'openai-compat', credential: 'sk-SECRET', proxy: 'http://proxy.example:3128', first_event_wait: 45, ...file } })
  expect(await screen.findByText(word)).toBeTruthy()
  for (const text of ['/srv/acc/f-1.json', '账号文件与网关一致', '45 秒']) expect(screen.getByText(text)).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/sk-SECRET|proxy\.example/)
})

test.each([
  ['changed', '文件已改动，尚未生效', true],
  ['missing', '账号文件不见了', false],
  ['unreadable', '账号文件读不了', false],
  ['invalid', '账号文件不合法', false],
] as const)('the config tab: file_status %s is worded, and only a current or changed file shows its text', async (status, word, editable) => {
  await mount('/accounts/f-1?tab=config', {}, { file_status: status, file: editable ? { adapter: 'openai-compat' } : { adapter: 'openai-compat', old: 'STALE-TEXT' } })
  expect(await screen.findByText(word)).toBeTruthy()
  expect([!!document.querySelector('pre.acct-file'), !!screen.queryByText('高级设置'), !!screen.queryByRole('link', { name: '重新添加' })]).toEqual([editable, editable, status === 'missing'])
  expect(document.body.textContent).not.toContain('STALE-TEXT')
})

test('the account is read every 10 seconds', async () => {
  await mount('/accounts/live-1')
  await loaded()
  expect(asked('account')).toHaveLength(1)
  await act(async () => void (await vi.advanceTimersByTimeAsync(9_000)))
  expect(asked('account')).toHaveLength(1)
  await act(async () => void (await vi.advanceTimersByTimeAsync(1_500)))
  await waitFor(() => expect(asked('account')).toHaveLength(2))
})

test('a second account group in the answers never joins this account: the project row and the 24-hour load read only the group keyed by this account', async () => {
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW, bucket_ms: HOUR }
      if (q.dimension === 'project') return { ...answer, groups: [group('proj-1', { calls: 1, attempts: 3, failed_attempts: 1 })] }
      if (q.project === undefined) return { ...answer, groups: [group('glm-a', { buckets: [hourly(3, 0), hourly(5, 1)] }), group('glm-b', { buckets: [hourly(13, 1), hourly(11, 2)] })] }
      return { ...answer, groups: [group('glm-b', { calls: 4, attempts: 7, failed_attempts: 5 }), group('glm-a', { calls: 1, attempts: 2, failed_attempts: 0 })] }
    },
  })
  await waitFor(() => expect([...document.querySelectorAll('.table tbody tr')].map((r) => [...r.querySelectorAll('td')].map((c) => c.textContent))).toEqual([['proj-1', '1', '2', '0']]))
  expect(screen.getByRole('group', { name: '24 小时调用 8 次' })).toBeTruthy()
})

test.each([
  ['other', ['冷却']],
  ['rate_limit', ['冷却', '被限流']],
  ['not-a-reason', ['冷却', '未知原因 not-a-reason']],
] as const)('a state reason of %s: the generic one adds no word, and never the literal `other`', async (state_reason, words) => {
  await mount('/accounts/r-1', {}, { state: 'cooling', state_reason: state_reason as AccountDetailView['state_reason'], recovers_at: null })
  await loaded()
  const labels = [...document.querySelectorAll('.state__text')].map((e) => e.textContent)
  expect(labels.length).toBeGreaterThan(0)
  for (const text of labels) expect(text).toBe(words.join(''))
})

const clearAnswer = (account: string) => ({ account, cleared: { account_cooldown: true, model_cooldowns: 0 }, remaining: { credential_locked: false, breaker: 'closed' as const, breaker_open_until: null } })

test('an account read as gone while the page is open: the old file is gone with it, the key stops being read, and the way back is offered', async () => {
  let reads = 0
  await mount('/accounts/gone-1?tab=config', {
    account: async (id) => {
      if (++reads > 1) throw fail('account_not_found', 404)
      return gone(id, { file: { adapter: 'openai-compat', note: 'SEEN-ONCE' } })
    },
  })
  expect(await screen.findByText(/SEEN-ONCE/)).toBeTruthy()
  await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
  expect(await screen.findByText('没有账号 gone-1')).toBeTruthy()
  expect(document.body.textContent).not.toContain('SEEN-ONCE')
  expect(screen.getByRole('link', { name: '回到账号' })).toBeTruthy()
  await act(async () => void (await vi.advanceTimersByTimeAsync(45_000)))
  expect(reads).toBe(2)
})

test('a cooling account that needs a person: the manual entry stays the main button and the cooldown can still be cleared', async () => {
  await mount('/accounts/cool-1', withUrl('https://pay.example/top'), { ...needing, state: 'cooling', recovers_at: LATER })
  expect((await screen.findByRole('link', { name: '去充值' })).getAttribute('href')).toBe('https://pay.example/top')
  expect(screen.getByRole('button', { name: '解除冷却' })).toBeTruthy()
})

const money = (currency: string, total: string) => ({ currency, total, granted: '0', topped_up: total })

test('the meter: no reading yet is told from no meter API by the preset; every currency shows as written, a negative balance included', async () => {
  await mount('/accounts/m-1', {}, { preset: 'glm-coding' })
  await waitFor(async () => expect(await fact('额度或余额')).toBe('还没有读数'))
  await leave()
  await mount('/accounts/m-2', {}, { preset: 'openai' })
  await waitFor(async () => expect(await fact('额度或余额')).toBe('无额度接口'))
  await leave()
  await mount('/accounts/m-3', {}, { preset: 'deepseek', quota: { windows: [], observed_at: LATER, balances: [money('CNY', '0.10'), money('USD', '-2')] } })
  await waitFor(async () => expect(await fact('额度或余额')).toMatch(/CNY 0\.10.*USD -2/))
})

test('the load bars are calls, the attempts come from the account group; no group, no answer yet and a group of its own are told apart', async () => {
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW, bucket_ms: HOUR }
      return { ...answer, groups: q.dimension === 'account' && q.project === undefined ? [group('glm-a', { calls: 3, attempts: 5, failed_attempts: 2, buckets: [hourly(3, 0)] })] : [] }
    },
  })
  await screen.findByText('尝试 5 次，其中失败 2 次')
  expect(document.querySelector('.obars__note')?.textContent, 'the two figures and nothing after them').toBe('尝试 5 次，其中失败 2 次')
  const drawn = [...document.querySelectorAll('.obars__col')].map((c) => c.getAttribute('aria-label')?.split(': ')[1])
  expect([drawn.length, drawn[0], drawn.slice(1).every((n) => n === '0')]).toEqual([25, '3', true])
  await leave()
  await mount('/accounts/glm-a', stats(() => []))
  expect(await screen.findByText('这段时间没有调用')).toBeTruthy()
  await leave()
  await mount('/accounts/glm-a', { callsStats: () => new Promise(() => undefined) })
  await loaded()
  expect(screen.queryByText('这段时间没有调用')).toBeNull()
  expect(screen.getAllByText('正在读取').length).toBeGreaterThan(0)
})

test('in English the attempts are two plain figures as well, a single one in the singular, and the failures tab says what it lists', async () => {
  setLang('en')
  try {
    for (const [attempts, failed_attempts, said] of [[1_141, 23, '1,141 attempts, 23 failed'], [1, 0, '1 attempt, 0 failed']] as const) {
      await mount('/accounts/glm-a', stats(() => [group('glm-a', { calls: 3, attempts, failed_attempts, buckets: [hourly(3, 0)] })]))
      await waitFor(() => expect(document.querySelector('.obars__note')?.textContent).toBe(said))
      await leave()
    }
    await mount('/accounts/glm-a?tab=failures', stats(() => []))
    await screen.findByText('No calls with failed attempts in this window')
    fireEvent.click(within(screen.getByRole('heading', { name: 'Recent failures' })).getByRole('button'))
    expect(screen.getByText('Calls with failed attempts')).toBeTruthy()
  } finally {
    setLang('zh-CN')
  }
})

test('in English the sentence that holds a time writes today small, and a long list of projects is called the top ten', async () => {
  setLang('en')
  try {
    const projects = Array.from({ length: 11 }, (_, i) => group(`p${i}`))
    await mount('/accounts/glm-a', { callsStats: async (q) => ({ ...(await first.callsStats(q)), window: WINDOW, groups: q.dimension === 'project' ? projects : [group('glm-a', { buckets: [hourly(3, 0)] })] }) }, { discovery: discovery({ models: ['a', 'b'], fetched_at: stats0.snapshot_at }) })
    expect((await screen.findByText(/^2 in the list/)).textContent).toMatch(/^2 in the list, fetched today \d\d:\d\d$/)
    expect(await screen.findByRole('heading', { name: 'Top 10 projects' })).toBeTruthy()
  } finally {
    setLang('zh-CN')
  }
})

test('a ledger that keeps only part of the span says from when, and the load is not called the 24 hours', async () => {
  await mount('/accounts/glm-a', { callsStats: async (q) => ({ ...(await first.callsStats(q)), window: { ...WINDOW, clipped: true }, bucket_ms: HOUR, groups: q.dimension === 'account' && q.project === undefined ? [group('glm-a', { buckets: [hourly(3, 0), hourly(5, 1)] })] : [] }) })
  expect((await screen.findAllByText(/^统计始于 /)).map((el) => el.className)).toEqual(['obars__note', 'panel__sub'])
  expect(screen.getByRole('group', { name: /起调用 8 次$/ })).toBeTruthy()
  expect(screen.queryByRole('group', { name: '24 小时调用 8 次' })).toBeNull()
  expect(await screen.findByText('这段时间没有项目用它')).toBeTruthy()
  expect(screen.queryByText('过去 24 小时没有项目用它')).toBeNull()
})

test('a project that cannot be read says so, not a dash for its attempts; refreshing everything never runs more than three project reads at once', async () => {
  let running = 0
  let peak = 0
  let reads = 0
  const names = Array.from({ length: 10 }, (_, i) => `p${String(i + 1).padStart(2, '0')}`)
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW }
      if (q.dimension === 'account' && q.project === undefined) return { ...answer, groups: [group('glm-a', { buckets: [hourly(3, 0)] })] }
      if (q.dimension === 'project') return { ...answer, groups: names.map((n) => group(n, { calls: 1 })) }
      peak = Math.max(peak, ++running)
      reads++
      await new Promise((r) => setTimeout(r, 30))
      running--
      if (q.project === 'p03') throw fail('internal_error', 500)
      return { ...answer, groups: [group('glm-a', { attempts: 2, failed_attempts: 0 })] }
    },
  })
  await waitFor(() => expect(reads).toBe(10))
  await waitFor(() => expect(screen.getAllByText('网关暂时不可用')).toHaveLength(1))
  expect(tableRows().find(([name]) => name === 'p03')?.[2]).toContain('网关暂时不可用')
  expect(tableRows().filter(([, , attempts]) => attempts === '—')).toEqual([])
  peak = 0
  await act(() => recover())
  await waitFor(() => expect(reads).toBe(20))
  expect(peak).toBeLessThanOrEqual(3)
})

test('what a cleared cooldown said stays after the button is gone; a restored quota shows its new reading', async () => {
  let state: AccountDetailView['state'] = 'cooling'
  await mount('/accounts/op-1', {
    ...stats(() => []),
    account: async (id) => gone(id, { state, recovers_at: state === 'cooling' ? LATER : null }),
    clearCooldown: async ({ account }) => ((state = 'normal'), clearAnswer(account)),
  })
  fireEvent.click(await screen.findByRole('button', { name: '解除冷却' }))
  await waitFor(() => expect(screen.queryByRole('button', { name: '解除冷却' })).toBeNull())
  expect(screen.getByRole('status').textContent).toContain('已解除冷却')
  await leave()
  let tight = true
  await mount('/accounts/op-2', {
    account: async (id) => gone(id, tight ? { state: 'quota_exhausted', recovers_at: LATER, can_restore_quota: true } : {}),
    restore: async ({ account }) => ((tight = false), { account, result: 'restored' as const, quota: { windows: [{ name: '5h', used_percent: 12, resets_at: LATER, span_seconds: 18000 }], observed_at: LATER } }),
  })
  fireEvent.click(await screen.findByRole('button', { name: '恢复额度' }))
  fireEvent.click(await screen.findByRole('button', { name: '确认恢复' }))
  await waitFor(() => expect(screen.queryByRole('button', { name: '恢复额度' })).toBeNull())
  expect(screen.getByRole('status').textContent).toMatch(/额度已恢复.*5h12%/)
})

test('an action whose outcome is unknown is checked by reading, never by sending it again', async () => {
  let reads = 0
  await mount('/accounts/op-1', {
    account: async (id) => (reads++, gone(id, { state: 'cooling', recovers_at: LATER })),
    clearCooldown: async () => { throw fail('network_error', 0) },
  })
  fireEvent.click(await screen.findByRole('button', { name: '解除冷却' }))
  expect(await screen.findByText('网关没有确认是否已生效')).toBeTruthy()
  const before = reads
  fireEvent.click(screen.getByRole('button', { name: '核对' }))
  await waitFor(() => expect(reads).toBeGreaterThan(before))
  await waitFor(() => expect(screen.queryByText('网关没有确认是否已生效')).toBeNull())
  expect(asked('clearCooldown')).toHaveLength(1)
})

test('a project whose read has not answered is reading, not "no records"', async () => {
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW }
      if (q.dimension === 'account' && q.project === undefined) return { ...answer, groups: [group('glm-a', { buckets: [hourly(3, 0)] })] }
      if (q.dimension === 'project') return { ...answer, groups: [group('p01', { calls: 1 })] }
      return new Promise(() => undefined)
    },
  })
  await waitFor(() => expect([...document.querySelectorAll('.table tbody tr')].map((r) => [...r.querySelectorAll('td')].map((c) => c.textContent))).toEqual([['p01', '1', '正在读取', '—']]))
})

test('a project read that waits for the ledger is read again every ten seconds', async () => {
  let tries = 0
  await mount('/accounts/glm-a', {
    callsStats: async (q) => {
      const answer = { ...(await first.callsStats(q)), window: WINDOW }
      if (q.dimension === 'account' && q.project === undefined) return { ...answer, groups: [group('glm-a', { buckets: [hourly(3, 0)] })] }
      if (q.dimension === 'project') return { ...answer, groups: [group('p01', { calls: 1 })] }
      if (++tries === 1) throw fail('ledger_not_ready', 503)
      return { ...answer, groups: [group('glm-a', { attempts: 4, failed_attempts: 1 })] }
    },
  })
  await screen.findByText('调用账本正在启动扫描，稍后自动刷新')
  await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
  await waitFor(() => expect(tableRows()).toEqual([['p01', '1', '4', '1']]))
})

test('the failures tab says from when the ledger keeps its calls when the window is clipped, with failures or without, and says nothing when the window is whole', async () => {
  const clipped = { ...WINDOW, clipped: true }
  await mount('/accounts/glm-a?tab=failures', stats(() => [], clipped))
  await screen.findByText('这段时间没有含失败尝试的调用')
  expect(document.querySelector('.acct-file__foot')?.textContent).toMatch(/^统计始于 /)
  await leave()
  const listed = await first.calls({ limit: 1 })
  await mount('/accounts/glm-a?tab=failures', { ...stats(() => [], clipped), calls: async () => ({ ...listed, rows: [listed.rows[0]], total: 1 }) })
  await screen.findByRole('link', { name: listed.rows[0].id })
  expect(document.querySelector('.acct-file__foot')?.textContent).toMatch(/^统计始于 /)
  await leave()
  await mount('/accounts/glm-a?tab=failures', stats(() => [], { ...WINDOW, clipped: false }))
  await screen.findByText('这段时间没有含失败尝试的调用')
  expect(document.querySelector('.acct-file__foot')).toBeNull()
})

test('the summary names the source tags in Mono, or a dash when the account has none, beside the lists that name it', async () => {
  const project = { ...((await first.config()).projects[0] as Awaited<ReturnType<AdminApi['config']>>['projects'][number]), name: 'eval', accounts: ['a1'] }
  await mount('/accounts/a1', { config: async () => ({ ...(await first.config()), projects: [project] }) }, { source_tags: ['cn', 'shared'] })
  await loaded()
  const cell = screen.getByText('分组标签', { selector: 'dt' }).nextElementSibling as HTMLElement
  expect([...cell.querySelectorAll('.chip.mono')].map((c) => c.textContent)).toEqual(['cn', 'shared'])
  await waitFor(async () => expect(await fact('项目名单')).toBe('eval'))
  await leave()
  await mount('/accounts/a1', {}, { source_tags: [] })
  await loaded()
  expect(await fact('分组标签')).toBe('—')
})

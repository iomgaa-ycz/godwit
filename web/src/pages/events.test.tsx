import '../i18n'
import { act, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../app/router'
import type { AdminApi } from '../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type EventsAnswer, type PoolEvent } from '../data/contract'
import { fmtClock } from '../lib/format'
import { EVENT_IDS } from '../mock/contract/events'
import { NOW_MS } from '../mock/contract/samples'
import { createWorld } from '../mock/contract/world'
import { asked, fetched, leaveApp, main, mountApp, mountOverHttp, queries, search, settled, where } from '../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const BAND_KINDS = 'kind=quota_exhausted%2Crate_limited%2Cupstream_down%2Ccredential_locked'
const eventUrls = (): string[] => fetched.filter((u) => u.startsWith('/admin/v1/events'))
const rows = (): HTMLElement[] => [...main().querySelectorAll<HTMLElement>('.evrow')]
const rowOf = (subject: string): HTMLElement => rows().find((r) => r.querySelector('.evt__name')?.textContent === subject) as HTMLElement
const blank = (over: Partial<PoolEvent> = {}): PoolEvent => ({
  id: EVENT_IDS.rate, kind: 'rate_limited', started_at: new Date(NOW_MS - 3_600_000).toISOString(), ended_at: null, accounts: ['glm-spare'], models: ['glm-5.3'], account_spans: [], policies: [], projects: [], affected_calls: 0, recovery: 'open', recovers_at: null, ...over,
})
const answerOf = async (events: PoolEvent[], over: Partial<EventsAnswer> = {}): Promise<EventsAnswer> => ({ ...(await world.events({})), total: events.length, events, ...over })
const serving = (events: PoolEvent[], over: Partial<EventsAnswer> = {}): Partial<AdminApi> => ({ events: async () => answerOf(events, over) })
const openRecent = async (name = '最近的事') => fireEvent.mouseDown(await within(main()).findByRole('tab', { name }))

test('every entrance asks for the events with the URL the design gives, and a page without an entrance asks for none', async () => {
  const urls: [string, RegExp[]][] = [
    ['/', [/^\/admin\/v1\/events\?limit=5&order=desc&period=7d&sort_by=end$/]],
    ['/?period=24h', [/^\/admin\/v1\/events\?limit=5&order=desc&period=last%3A24h&sort_by=end$/]],
    ['/accounts', [new RegExp(`^/admin/v1/events\\?${BAND_KINDS}&limit=500&period=last%3A24h$`)]],
    ['/projects/alpha', [/^\/admin\/v1\/events\?limit=5&order=desc&period=7d&project=alpha&sort_by=end$/]],
    ['/accounts/glm-main', [new RegExp(`^/admin/v1/events\\?account=glm-main&${BAND_KINDS}&limit=500&period=last%3A24h$`)]],
  ]
  for (const [path, want] of urls) {
    await mountOverHttp(path)
    await settled()
    await waitFor(() => expect(eventUrls().length, path).toBeGreaterThan(0))
    expect(eventUrls().length, path).toBe(want.length)
    want.forEach((re, i) => expect(eventUrls()[i], path).toMatch(re))
    await leaveApp()
  }
  for (const path of ['/calls/refused', '/settings', '/kit', '/calls/100081', '/projects/alpha?tab=calls']) {
    await mountOverHttp(path)
    await settled()
    expect(eventUrls(), path).toEqual([])
    await leaveApp()
  }
})

test('the same entrances ask the development backend for events, and the pages without one do not', async () => {
  for (const path of ['/', '/accounts', '/projects/alpha', '/accounts/glm-main']) {
    await mountApp(path)
    await settled()
    await waitFor(() => expect(queries('events').length, path).toBeGreaterThan(0))
    await leaveApp()
  }
  for (const path of ['/calls/refused', '/settings', '/kit']) {
    await mountApp(path)
    await settled()
    expect(Object.keys(asked).filter((name) => /event/i.test(name)), path).toEqual([])
    await leaveApp()
  }
})

test('the account detail page asks for its events once, beside its 24-hour statistics and not after them, and draws them on the window of the statistics', async () => {
  let release = () => {}
  const gate = new Promise<void>((go) => (release = go))
  await mountApp('/accounts/glm-main', { callsStats: async (q) => (await gate, world.callsStats(q)) })
  await waitFor(() => expect(queries('events')).toEqual([{ account: 'glm-main', kind: 'quota_exhausted,rate_limited,upstream_down,credential_locked', period: 'last:24h', limit: 500 }]))
  expect(main().querySelector('.band')).toBeNull()
  release()
  await settled()
  await waitFor(() => expect(main().querySelectorAll('.band--detail')).toHaveLength(1))
  expect(queries('events')).toHaveLength(1)
})

test('an old address with an event and an impact keeps both and the whole ledger, and every request that can carries them', async () => {
  const id = EVENT_IDS.relay
  const address = `/calls?event=${id}&event_impact=absorbed&period=all`
  await mountOverHttp(address)
  await settled()
  expect(search()).toEqual({ event: id, event_impact: 'absorbed', period: 'all' })
  const calls = fetched.filter((u) => u.startsWith('/admin/v1/calls') && !/\/calls\/\d/.test(u))
  expect(calls.length).toBeGreaterThan(2)
  for (const url of calls) {
    expect(url).toContain(`event=${id}`)
    expect(url).toContain('event_impact=absorbed')
    if (url.includes('segment=running')) expect(url).not.toMatch(/period=|start_time=|end_time=/)
    else expect(url).toContain('period=all')
  }
  expect(calls.some((u) => u.includes('segment=running') && u.includes('limit=1'))).toBe(true)
  expect(calls.some((u) => u.startsWith('/admin/v1/calls?') && u.includes('limit=100'))).toBe(true)
  expect(calls.some((u) => u.startsWith('/admin/v1/calls/stats?'))).toBe(true)
})

test.each(['event=none&event_impact=moved', 'event=x', 'event_impact=bad'])('the calls page stops at %s and sends nothing', async (query) => {
  await mountApp(`/calls?${query}`)
  await settled()
  expect(queries('calls')).toEqual([])
  expect(queries('callsStats')).toEqual([])
  expect(main().textContent).toContain('清除筛选')
})

test('the home page lists the five going events, each by its subject, with what it touched and how it stands', async () => {
  await mountApp('/')
  await openRecent()
  await waitFor(() => expect(within(within(main()).getByRole('tabpanel')).getAllByRole('link')).toEqual(rows()))
  expect(rows()).toHaveLength(5)
  const text = (subject: string): string => rowOf(subject).textContent ?? ''
  expect(text('glm-spare')).toContain('影响 1 件活 · 1 次调用')
  expect(text('glm-spare')).toContain(`进行中 · 预计 ${fmtClock(NOW_MS + 13 * 60_000)} 恢复`)
  expect(text('minimax-a')).toContain('影响 1 件活 · 1 次调用')
  expect(text('minimax-a')).toContain(`预计 ${fmtClock(NOW_MS + 2 * 3_600_000)} 恢复`)
  expect(text('codex-a')).toContain('没有影响到调用')
  expect(text('codex-a')).toContain('要你处理')
  for (const subject of ['qwen3-coder-plus', 'deepseek-v4-pro']) {
    expect(text(subject)).toContain('没有影响到调用')
    expect(text(subject)).toContain('进行中')
    expect(text(subject)).not.toContain('预计')
  }
  expect(within(main()).getAllByRole('link', { name: '查看全部' }).map((a) => a.getAttribute('href'))).toContain('/admin/accounts')
  expect(main().querySelector('.evblock .evt__name.mono')).not.toBeNull()
  expect(main().querySelector('.evt__kind.mono')).toBeNull()
})

test('each row opens the calls of its event over the whole ledger', async () => {
  await mountApp('/')
  await waitFor(() => expect(rows()).toHaveLength(5))
  for (const row of rows()) expect(row.getAttribute('href')).toMatch(/^\/admin\/calls\?event=ev-[a-z_]+-\d{13}-[0-9a-f]{32}&period=all$/)
})

test('the outcome follows the list of accounts that need a person and the end of the event, never the event\'s own recovery word', async () => {
  const status = async () => ({ ...(await world.status()), accounts: { total: 3, callable: 1, needs_person: ['ds-mixed'] } })
  const events = [
    blank({ ended_at: new Date(NOW_MS - 60_000).toISOString(), recovery: 'over' }),
    blank({ id: EVENT_IDS.lock, kind: 'credential_locked', accounts: ['glm-spare'], recovery: 'person', models: ['m1'] }),
    blank({ id: EVENT_IDS.quota, kind: 'quota_exhausted', accounts: ['ds-mixed'], recovery: 'open', models: ['m2'] }),
    blank({ id: EVENT_IDS.breaker, kind: 'rate_limited', accounts: ['x-1'], projects: [], affected_calls: 2, recovery: 'open', models: ['m3'] }),
    blank({ id: EVENT_IDS.probe, kind: 'rate_limited', accounts: ['x-2', 'x-3'], projects: ['alpha'], affected_calls: 5, models: ['m4'] }),
  ]
  await mountApp('/', { status, ...serving(events) })
  await waitFor(() => expect(rows()).toHaveLength(5))
  const texts = rows().map((r) => r.textContent ?? '')
  expect(texts[0]).toContain('已恢复')
  expect(texts[1]).toContain('进行中')
  expect(texts[1]).not.toContain('要你处理')
  expect(texts[2]).toContain('要你处理')
  expect(texts[3]).toContain('影响 2 次调用')
  expect(texts[4]).toContain('影响 1 件活 · 5 次调用')
})

test('the home block says when nothing happened, while it reads, and why it cannot be read', async () => {
  await mountApp('/', serving([], { total: 0 }))
  await waitFor(() => expect(main().textContent).toContain('过去 7 天账号池没出过事'))
  await leaveApp()
  await mountApp('/', { events: () => new Promise(() => undefined) })
  await waitFor(() => expect(main().querySelector('.evblock')?.textContent).toContain('正在读取'))
  await leaveApp()
  for (const [code, words] of [['ledger_unavailable', '调用账本没有启用'], ['ledger_not_ready', '调用账本正在启动扫描'], ['ledger_failed', '读取调用账本出错']] as const) {
    await mountApp('/', { events: () => Promise.reject({ code, status: 503 }) })
    await waitFor(() => expect(main().querySelector('.evblock')?.textContent).toContain(words))
    await leaveApp()
  }
})

test('the block lists what it was given and has no word on how complete that is, whatever the answer says of itself', async () => {
  const said: (string | null | undefined)[] = []
  for (const partial of [true, false]) {
    await mountApp('/', serving([blank()], { partial }))
    await waitFor(() => expect(rows()).toHaveLength(1))
    said.push(main().querySelector('.evblock')?.textContent)
    await leaveApp()
  }
  expect(said[0]).toContain('glm-spare 被限流')
  expect(said[0]).toBe(said[1])
  expect(said[0]).not.toMatch(/完整|漏/)
})

test('the home block is read again every fifteen seconds', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    await mountApp('/')
    await waitFor(() => expect(rows()).toHaveLength(5))
    expect(queries('events')).toHaveLength(1)
    await act(async () => void (await vi.advanceTimersByTimeAsync(30_500)))
    expect(queries('events')).toHaveLength(3)
  } finally {
    vi.useRealTimers()
  }
})

test('a change of thresholds shows once, whatever the object holding them; the same content shows nothing', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    let reads = 0
    const events = async (q: Parameters<AdminApi['events']>[0]) => {
      const a = await world.events(q)
      reads++
      const config = structuredClone(a.events_config)
      if (reads >= 3) config.budget.hits += 1
      return { ...a, events_config: config }
    }
    await mountApp('/', { events })
    await waitFor(() => expect(rows()).toHaveLength(5))
    await act(async () => void (await vi.advanceTimersByTimeAsync(15_500)))
    expect(main().textContent).not.toContain('阈值或开关已改')
    await act(async () => void (await vi.advanceTimersByTimeAsync(15_000)))
    await waitFor(() => expect(main().textContent).toContain('阈值或开关已改，事件已按新设置重算'))
  } finally {
    vi.useRealTimers()
  }
})

test('the project page lists the events of its jobs after the reasons, with the link of the home page and no project in it', async () => {
  await mountOverHttp('/projects/alpha')
  await waitFor(() => expect(rows()).toHaveLength(3))
  const text = (subject: string): string => rowOf(subject).textContent ?? ''
  expect(text('glm-spare')).toContain('影响 1 件活 · 1 次调用')
  expect(text('deepseek-v4-pro')).toContain('影响 2 件活 · 3 次调用')
  expect(text('deepseek-v4-pro')).toContain('已恢复')
  expect(text('glm-5.3')).toContain('影响 1 件活 · 1 次调用')
  expect(text('glm-5.3')).toContain('已恢复')
  expect(main().querySelector('.evblock')?.querySelector('h2')?.textContent).toBe('受影响的事')
  for (const row of rows()) expect(row.getAttribute('href')).not.toContain('project=')
})

test('the project block is absent while it reads and when it is empty, and it says what failed', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  await mountApp('/projects/alpha', { events: async () => (await gate, answerOf([], { total: 0 })) as never })
  await waitFor(() => expect(main().textContent).toContain('没救回来的原因'))
  expect(main().querySelector('.evblock')).toBeNull()
  release()
  await act(() => new Promise((r) => setTimeout(r, 20)))
  expect(main().querySelector('.evblock')).toBeNull()
  await leaveApp()
  await mountApp('/projects/alpha', { events: () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(main().querySelector('.evblock')?.textContent).toContain('读取调用账本出错'))
})

test('a project block that was empty and then fails to read says what failed, not that nothing happened', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    let n = 0
    await mountApp('/projects/alpha', {
      events: async () => {
        if (n++ === 0) return answerOf([], { total: 0 }) as never
        throw { code: 'ledger_failed', status: 503 }
      },
    })
    await waitFor(() => expect(queries('events')).toHaveLength(1))
    expect(main().querySelector('.evblock')).toBeNull()
    await act(async () => void (await vi.advanceTimersByTimeAsync(31_000)))
    await waitFor(() => expect(main().querySelector('.evblock')?.textContent).toContain('读取调用账本出错'))
    expect(main().querySelector('.evblock')?.textContent).not.toMatch(/没出过事|\{\{/)
  } finally {
    vi.useRealTimers()
  }
})

test('the project block is read again every thirty seconds', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    await mountApp('/projects/alpha', serving([blank({ projects: ['alpha'], affected_calls: 1 })], { partial: true }))
    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(main().querySelector('.evblock')?.textContent).not.toMatch(/完整|漏/)
    expect(queries('events')).toHaveLength(1)
    await act(async () => void (await vi.advanceTimersByTimeAsync(31_000)))
    expect(queries('events')).toHaveLength(2)
  } finally {
    vi.useRealTimers()
  }
})

test('the two languages both word the home block', async () => {
  const { setLang } = await import('../i18n')
  setLang('en')
  try {
    await mountApp('/')
    await waitFor(() => expect(rows()).toHaveLength(5))
    expect(within(main()).getByRole('tab', { name: 'Recent events' })).toBeTruthy()
    expect(rowOf('codex-a').textContent).toContain('Needs you')
  } finally {
    setLang('zh-CN')
  }
})

test('a row is a real link, an a with an href that Enter follows natively, and opens the calls of its event', async () => {
  await mountApp('/')
  await openRecent()
  await waitFor(() => expect(rows()).toHaveLength(5))
  const link = within(main()).getAllByRole('link').find((a) => a.classList.contains('evrow')) as HTMLElement
  expect(link.tagName).toBe('A')
  expect(link.getAttribute('href')).toMatch(/^\/admin\/calls\?event=/)
  fireEvent.click(link)
  await waitFor(() => expect(where()).toMatch(/^\/admin\/calls\?event=ev-.*&period=all$/))
  expect(router.state.location.search).toMatchObject({ period: 'all' })
})

test.each([
  ['/', 5, 15_500],
  ['/projects/alpha', 3, 31_000],
] as const)('rows already shown at %s stay when a later read fails, under the words of that failure and a retry that reads again', async (path, n, wait) => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    let ledger = true
    await mountApp(path, { events: async (q) => (ledger ? world.events(q) : Promise.reject({ code: 'ledger_failed', status: 503 })) })
    await waitFor(() => expect(rows()).toHaveLength(n))
    if (path === '/') await openRecent()
    const block = () => main().querySelector('.evblock') as HTMLElement
    ledger = false
    await act(async () => void (await vi.advanceTimersByTimeAsync(wait)))
    await waitFor(() => expect(block().textContent).toContain('读取调用账本出错，详情见网关日志'))
    expect(rows()).toHaveLength(n)
    expect(block().querySelector('.empty-line + .evlist')).not.toBeNull()
    const reads = queries('events').length
    ledger = true
    fireEvent.click(within(block()).getByRole('button', { name: '重试' }))
    await waitFor(() => expect(block().textContent).not.toContain('读取调用账本出错'))
    expect(queries('events')).toHaveLength(reads + 1)
    expect(rows()).toHaveLength(n)
  } finally {
    vi.useRealTimers()
  }
})

test.each(['/calls?ev=', '/accounts?ev=', '/accounts/glm-main?ev='])('an empty ev at %s opens no panel and leaves the address', async (path) => {
  await mountApp(path)
  await settled()
  expect(document.querySelector('[role="dialog"]')).toBeNull()
  expect(search()).not.toHaveProperty('ev')
  expect(queries('event')).toEqual([])
})

test('English counts one job and one call in the singular and more in the plural', async () => {
  const { setLang } = await import('../i18n')
  setLang('en')
  try {
    await mountApp('/', serving([
      blank({ projects: ['alpha'], affected_calls: 1 }),
      blank({ id: EVENT_IDS.lock, kind: 'credential_locked', models: ['m1'], projects: ['alpha', 'beta'], affected_calls: 3 }),
      blank({ id: EVENT_IDS.quota, kind: 'quota_exhausted', models: ['m2'], affected_calls: 1 }),
      blank({ id: EVENT_IDS.breaker, models: ['m3'], affected_calls: 2 }),
    ]))
    await waitFor(() => expect(rows()).toHaveLength(4))
    expect(rows().map((r) => r.querySelector('.evrow__sub')?.textContent)).toEqual(['Touched 1 job · 1 call · Ongoing', 'Touched 2 jobs · 3 calls · Ongoing', 'Touched 1 call · Ongoing', 'Touched 2 calls · Ongoing'])
  } finally {
    setLang('zh-CN')
  }
})

test('a row joins what it touched and how it stands as two phrases, the dot inside the second one', async () => {
  await mountApp('/')
  await waitFor(() => expect(rows()).toHaveLength(5))
  const sub = rowOf('glm-spare').querySelector('.evrow__sub') as HTMLElement
  expect(sub.classList.contains('phrases')).toBe(true)
  expect([...sub.children].map((c) => c.className)).toEqual(['phrases__part', 'phrases__part'])
  expect([...sub.children].map((c) => c.querySelector(':scope > .phrases__dot') !== null)).toEqual([false, true])
  expect(sub.textContent).toBe(`影响 1 件活 · 1 次调用 · 进行中 · 预计 ${fmtClock(NOW_MS + 13 * 60_000)} 恢复`)
})

test('where the home block stands alone its title counts the events of the chosen window', async () => {
  const alone = { ...SINGLE_ADMIN_CAPABILITIES, permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read') }
  for (const [path, words] of [['/', '共 8 件，只列最近 5 件'], ['/?period=24h', '共 7 件，只列最近 5 件']]) {
    await mountApp(path, {}, alone)
    await waitFor(() => expect(rows()).toHaveLength(5))
    expect(main().querySelector('.evblock')?.textContent, path).toMatch(new RegExp(`^最近的事${words}`))
    await leaveApp()
  }
})

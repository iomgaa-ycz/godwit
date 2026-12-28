import { setLang } from '../../i18n'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../data/api'
import type { EventsAnswer, PoolEvent, StatsGroup } from '../../data/contract'
import { EVENT_IDS } from '../../mock/contract/events'
import { entries, leaveApp, main, mountApp, queries, search, settled, where } from '../../mock/harness'
import { createWorld } from '../../mock/contract/world'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const rowOf = (id: string): HTMLElement => [...main().querySelectorAll<HTMLElement>('tbody tr')].find((r) => r.querySelector('td.table__primary .mono')?.textContent === id) as HTMLElement
const bandOf = (id: string): HTMLElement => rowOf(id).querySelector('.band-block') as HTMLElement
const press = (el: Element) => {
  fireEvent.pointerDown(el, { button: 0, pointerType: 'mouse' })
  fireEvent.mouseDown(el)
  fireEvent.pointerUp(el, { button: 0, pointerType: 'mouse' })
  fireEvent.mouseUp(el)
  fireEvent.click(el)
}
const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const trigger = (id: string): HTMLElement => bandOf(id).querySelector('button') as HTMLElement
const label = (id: string): string | null => (trigger(id) ?? bandOf(id)).getAttribute('aria-label')
/** What the blocks of a strip show, oldest first: `idle`, `on-2`, `cooldown`, and `+lost` under a red cap. */
const hours = (strip: Element): string[] => [...strip.querySelectorAll('.band__hour')].map((e) => e.className.replace('band__hour band__hour--', '').replace(' has-lost', '+lost'))
/** The places of the blocks that show this, and how many blocks there are. */
const at = (id: string, look: string): number[] => hours(bandOf(id)).flatMap((h, i) => (h === look ? [i] : []))
/** What the card behind `name` explains, read with the card held open: the states in order, and the looks of the first. */
const legend = async (name = '图例'): Promise<{ names: (string | null)[]; first: string[] }> => {
  const key = within(main()).getByRole('button', { name })
  press(key)
  await tick()
  const card = document.querySelector('.band-key') as HTMLElement
  const said = { names: [...card.querySelectorAll('dt')].map((e) => e.textContent), first: hours(card.querySelector('.band-key__look') as HTMLElement) }
  press(key)
  await tick()
  expect(document.querySelector('.band-key')).toBeNull()
  return said
}

test('a strip has 24 blocks and names the calls and the spans of its own account; one with neither is an image, not a button', async () => {
  await mountApp('/accounts')
  await settled()
  await waitFor(() => expect(bandOf('deepseek-b')).not.toBeNull())
  expect(label('glm-main')).toBe('glm-main 过去 24 小时：40 个调用')
  expect(label('deepseek-b')).toBe('deepseek-b 过去 24 小时：40 个调用、熔断 1 段')
  for (const id of ['ds-mixed', 'qwen.backup', 'ds-probe']) expect(label(id), id).toBe(`${id} 过去 24 小时：熔断 1 段`)
  for (const id of ['glm-spare', 'minimax-a']) expect(label(id), id).toBe(`${id} 过去 24 小时：冷却 1 段`)
  expect(label('codex-a')).toBe('codex-a 过去 24 小时：凭据锁定 1 段')
  expect([label('custom-a'), bandOf('custom-a').getAttribute('role'), trigger('custom-a')]).toEqual(['custom-a 过去 24 小时没有调用，也没有冷却、熔断或锁定', 'img', null])
  for (const id of ['glm-main', 'deepseek-b', 'codex-a', 'custom-a']) expect(hours(bandOf(id)), id).toHaveLength(24)
  expect(at('deepseek-b', 'breaker')).toEqual([12, 13, 14])
  expect(new Set(hours(bandOf('glm-main')))).toEqual(new Set(['on-1', 'idle']))
  expect(new Set(hours(bandOf('custom-a')))).toEqual(new Set(['idle']))
  expect(queries('callsStats')).toEqual([
    { dimension: 'account', period: 'last:24h' },
    { dimension: 'model', period: 'last:24h' },
    { dimension: 'model', outcome: 'refused', start_time: expect.any(String), end_time: expect.any(String) },
  ])
})

const span = (account: string, channel: 'cooldown' | 'breaker' | 'credential', from: string, to: string | null) => ({ account, channel, started_at: from, ended_at: to })
const ev = (spans: PoolEvent['account_spans'], over: Partial<PoolEvent> = {}): PoolEvent => ({
  id: EVENT_IDS.rate, kind: 'rate_limited', started_at: spans[0]?.started_at ?? '', ended_at: null, accounts: spans.map((s) => s.account), models: ['glm-5.3'], account_spans: spans, policies: [], projects: [], affected_calls: 0, recovery: 'open', recovers_at: null, ...over,
})
const window24 = { period: 'last:24h', from: '2026-12-16T08:00:00.000000000Z', to: '2026-12-17T08:00:00.000000000Z', requested_from: null as string | null, clipped: false }
const serving = (events: PoolEvent[], over: Partial<EventsAnswer> = {}, window: Partial<typeof window24> = {}): Partial<AdminApi> => ({
  events: async (q) => ({ ...(await world.events(q)), total: events.length, events, window: { ...window24, ...window }, ...over }),
})
/** The day's calls of some accounts, as [hour of the window, calls, of them lost]. */
const counting = (of: Record<string, [number, number, number?][]>, window: Partial<typeof window24> = {}): Partial<AdminApi> => ({
  callsStats: async (q) => {
    const answer = await world.callsStats(q)
    const parts = (calls: number, lost: number) => ({ calls, segments: { ...answer.total.segments, first_try: calls - lost, recovered: 0, not_recovered: lost, other: 0, undetermined: 0 } })
    const when = (hour: number) => new Date(Date.parse(window24.from) + hour * 3_600_000).toISOString().replace('Z', '000000Z')
    const sum = (list: [number, number, number?][], i: 1 | 2) => list.reduce((n, x) => n + (x[i] ?? 0), 0)
    const groups = Object.entries(of).map(([key, list]): StatsGroup => ({ ...answer.total, key, ...parts(sum(list, 1), sum(list, 2)), buckets: list.map(([hour, calls, lost = 0]) => ({ from: when(hour), to: when(hour + 1), ...parts(calls, lost) })) }))
    return { ...answer, window: { ...window24, ...window }, bucket_ms: 3_600_000, groups }
  },
})
const failing = { code: 'internal_error', status: 500 }

test('a span shows in every hour it has a part of, a minute as well as a day: one still open reaches the last block, one from before the window begins at the first', async () => {
  const spans = [span('glm-spare', 'cooldown', '2026-12-17T06:00:00Z', null), span('codex-a', 'credential', '2026-12-15T00:00:00Z', '2026-12-16T20:00:00Z'), span('ds-probe', 'breaker', '2026-12-17T07:59:00Z', null), span('minimax-a', 'cooldown', '2026-12-16T08:30:00Z', '2026-12-16T08:31:00Z')]
  await mountApp('/accounts', { ...serving([ev(spans)]), ...counting({}) })
  await waitFor(() => expect(at('glm-spare', 'cooldown')).toEqual([22, 23]))
  expect(at('codex-a', 'credential')).toEqual(Array.from({ length: 12 }, (_, i) => i))
  expect([at('ds-probe', 'breaker'), at('minimax-a', 'cooldown')]).toEqual([[23], [0]])
})

test('an hour is green by its calls, takes the colour of its worst trouble before that, and has a red cap when a call of it was not recovered', async () => {
  const spans = [span('glm-spare', 'cooldown', '2026-12-16T13:10:00Z', '2026-12-16T13:20:00Z')]
  await mountApp('/accounts', { ...serving([ev(spans)]), ...counting({ 'glm-spare': [[1, 9], [2, 10], [3, 99, 1], [4, 100], [5, 30, 2]] }) })
  await waitFor(() => expect(hours(bandOf('glm-spare')).slice(0, 7)).toEqual(['idle', 'on-1', 'on-2', 'on-2+lost', 'on-3', 'cooldown+lost', 'idle']))
  expect(label('glm-spare')).toBe('glm-spare 过去 24 小时：248 个调用、3 个没救回来、冷却 1 段')
})

test('a press on the strip of a healthy account opens its day: the calls, the busiest hour, nothing wrong, and a way to the calls', async () => {
  await mountApp('/accounts', { ...serving([]), ...counting({ 'glm-spare': [[1, 9], [4, 1250], [9, 41]] }) })
  await waitFor(() => expect(trigger('glm-spare')).not.toBeNull())
  press(trigger('glm-spare'))
  await tick()
  const pop = document.querySelector('.pop') as HTMLElement
  expect(pop.getAttribute('aria-label')).toBe('glm-spare 的 24 小时')
  expect(pop.querySelector('.daycard__sum')?.textContent).toBe('1,300 个调用查看这些调用')
  expect(pop.textContent).toMatch(/最忙 .*\d\d:\d\d.*，1,250 个调用/)
  expect(pop.textContent).toContain('没有冷却、熔断或锁定')
  expect([...pop.querySelectorAll<HTMLElement>('.daycard__bar')].flatMap((bar, i) => (bar.style.minHeight === '2px' ? [[i, Math.round(parseFloat(bar.style.height))]] : []))).toEqual([[1, 1], [4, 100], [9, 3]])
  expect(within(pop).getByRole('link', { name: '查看这些调用' }).getAttribute('href')).toBe('/admin/calls?account=glm-spare&period=24h')
  expect(where()).toBe('/admin/accounts')
})

test('in English the busiest hour is told in a sentence, with today written small', async () => {
  setLang('en')
  try {
    await mountApp('/accounts', { ...serving([]), ...counting({ 'glm-spare': [[1, 9], [23, 41]] }) })
    await waitFor(() => expect(trigger('glm-spare')).not.toBeNull())
    press(trigger('glm-spare'))
    await tick()
    expect(document.querySelector('.pop')?.textContent).toMatch(/Busiest (today|Wed) \d\d:\d\d – (today )?\d\d:\d\d, 41 calls/)
  } finally {
    setLang('zh-CN')
  }
})

test.each([
  ['cannot be read', () => Promise.reject(failing)],
  ['are still on their way', () => new Promise<never>(() => undefined)],
])('when the calls %s the strips still show every trouble, in a list that is there to use', async (_, callsStats) => {
  await mountApp('/accounts', { ...serving([ev([span('glm-spare', 'cooldown', '2026-12-17T06:00:00Z', null)])]), callsStats })
  await waitFor(() => expect(at('glm-spare', 'cooldown')).toEqual([22, 23]))
  expect(at('glm-spare', 'quiet')).toHaveLength(22)
  expect(label('glm-spare')).toBe('glm-spare 过去 24 小时：冷却 1 段')
  expect([label('glm-main'), bandOf('glm-main').getAttribute('role')]).toEqual(['glm-main 过去 24 小时没有冷却、熔断或锁定', 'img'])
  press(trigger('glm-spare'))
  await tick()
  expect(document.querySelector('.pop')?.textContent).toContain('调用数没读到，只标出冷却、熔断和锁定')
})

test('the head of the list keeps to its title: the legend, with every block a strip can have, is one press away, and the head of the column says where a day begins and ends', async () => {
  await mountApp('/accounts')
  await settled()
  await waitFor(() => expect(bandOf('glm-main')).not.toBeNull())
  expect(main().querySelector('.acct-table .panel__head')?.textContent).toBe('账号列表按主模型分组图例全部收起')
  expect(await legend()).toEqual({ names: ['有调用', '空闲', '冷却', '熔断', '凭据锁定', '没救回来'], first: ['on-1', 'on-2', 'on-3'] })
  expect([...(main().querySelector('thead .band-head')?.childNodes ?? [])].map((n) => n.textContent)).toEqual(['-24h', '24 小时', '现在'])
  await leaveApp()
  await mountApp('/accounts', { callsStats: () => Promise.reject(failing) })
  await waitFor(() => expect(at('glm-main', 'quiet')).toHaveLength(24))
  expect(await legend()).toEqual({ names: ['没有异常', '冷却', '熔断', '凭据锁定'], first: ['quiet'] })
})

const rule = (css: string, selector: string): string => css.match(new RegExp(`(?:^|\\n)${selector.replace(/[.+*?^${}()|[\]\\]/g, '\\$&')}\\s*\\{([^}]*)\\}`))?.[1] ?? ''

test('the layout rules: a row is a table line inset like the panel title, two lines on a narrow screen; a title never folds its words, the impact table gives its width to the outcome', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/events/events.css'), 'utf8')
  expect(rule(css, '.evrow')).toMatch(/padding:\s*4px 16px/)
  expect(rule(css, '.evrow')).toMatch(/min-height:\s*40px/)
  expect(rule(css, '.evlist li + li')).toMatch(/border-top/)
  expect(rule(css, '.evt')).toMatch(/flex-wrap:\s*wrap/)
  expect(css).toMatch(/\.evt__more,\s*\.evt__kind\s*\{\s*white-space:\s*nowrap/)
  expect(css).toMatch(/\.evimpact tbody td:nth-child\(2\)\s*\{[^}]*(?:^|[;{\s])width:\s*100%[^}]*word-break:\s*keep-all/)
  expect(rule(css, '.evt__head')).toMatch(/min-width:\s*0/)
  expect(rule(css, '.evt__head')).toMatch(/max-width:\s*100%/)
  expect(css).toMatch(/\.evimpact td\.mono,\s*\.evimpact tfoot span,\s*\.evimpact th\.num\s*\{\s*white-space:\s*nowrap/)
  expect(rule(css, '.evrow')).toMatch(/grid-template-columns:\s*96px minmax\(0, 1fr\) 210px 240px 14px/)
  expect(css).toMatch(/@media \(max-width: 1240px\)\s*\{\s*\.evrow\s*\{\s*grid-template-columns:\s*88px minmax\(0, 1fr\) 14px/)
  expect(rule(css, '.evblock__note')).toMatch(/padding:\s*10px 16px/)
  expect(css).toMatch(/\.evimpact thead th:nth-child\(2\),\s*\.evimpact tbody td:nth-child\(2\)\s*\{/)
})

test('phrases wrap whole, or inside when wider than the line, and the dot of a phrase that starts a line lies left of the box, where the clip cuts it and the focus ring stays', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/events/events.css'), 'utf8')
  expect(rule(css, '.phrases')).toMatch(/flex-wrap:\s*wrap/)
  expect(rule(css, '.phrases')).toMatch(/column-gap:\s*1em/)
  expect(rule(css, '.phrases')).toMatch(/clip-path:\s*inset\(-4px\)/)
  expect(rule(css, '.phrases__part')).toMatch(/position:\s*relative/)
  expect(rule(css, '.phrases__part')).not.toMatch(/white-space/)
  expect(rule(css, '.phrases__dot')).toMatch(/position:\s*absolute/)
  expect(rule(css, '.phrases__dot')).toMatch(/right:\s*100%/)
  expect(rule(css, '.phrases__dot')).toMatch(/width:\s*1em/)
  expect(rule(css, '.phrases__dot')).toMatch(/white-space:\s*nowrap/)
  expect(rule(css, '.phrases--end')).toMatch(/justify-content:\s*flex-end/)
  expect(rule(css, '.phrases--end .phrases__dot')).toMatch(/left:\s*100%/)
})

test('the hours before the records of the ledger are blocks of their own, and the legend names them only then', async () => {
  const kept = { clipped: true, from: '2026-12-16T20:00:00.000000000Z', requested_from: '2026-12-16T08:00:00.000000000Z' }
  await mountApp('/accounts', { ...serving([], {}, kept), ...counting({ 'glm-spare': [[12, 5], [23, 1]] }, kept) })
  await waitFor(() => expect(at('glm-spare', 'none')).toEqual(Array.from({ length: 12 }, (_, i) => i)))
  expect([at('glm-spare', 'on-1'), hours(bandOf('glm-spare')).length]).toEqual([[12, 23], 24])
  expect((await legend()).names.at(-1)).toBe('无记录')
})

test('the colours of a block: green deepens with the calls, cooling is amber, a breaker striped amber, a locked credential red with a keyhole; a pale one has an edge', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/events/events.css'), 'utf8')
  const of = (state: string): string => rule(css, `.band__hour--${state}`)
  expect([of('on-1'), of('on-2'), of('on-3')].map((x) => x.match(/--fill: var\(--([\w-]+)\)/)?.[1])).toEqual(['ok-soft', 'ok', 'ok-strong'])
  expect(of('cooldown')).toMatch(/--fill: repeating-linear-gradient\(45deg, .*var\(--strip-cool\)/)
  expect(of('breaker')).toMatch(/--fill: repeating-linear-gradient\([^;]*var\(--color-warn\)[^;]*var\(--color-paper\)/)
  expect(of('credential')).toMatch(/--fill: radial-gradient\([^;]*var\(--surface\)[^;]*, var\(--bad\);/)
  expect([of('on-1'), of('cooldown'), of('breaker')].map((x) => x.match(/--edge: var\(--([\w-]+)\)/)?.[1])).toEqual(['ok-line', 'warn-text', 'warn-text'])
  expect(css).toMatch(/\.band__hour\.has-lost::after\s*\{[^}]*background: var\(--bad\)/)
})

test('a press on the plain text of a popover inside a table row changes nothing, and its link opens the panel and closes the popover', async () => {
  await mountApp('/accounts')
  await settled()
  await waitFor(() => expect(trigger('deepseek-b')).not.toBeNull())
  const before = entries()
  press(trigger('deepseek-b'))
  await tick()
  const pop = document.querySelector('.pop') as HTMLElement
  expect(pop).not.toBeNull()
  press(within(pop).getByText('熔断'))
  await tick()
  expect(where()).toBe('/admin/accounts')
  expect(entries()).toBe(before)
  press(within(pop).getByRole('link', { name: '查看这件事' }))
  await tick()
  expect(search().ev).toBe(EVENT_IDS.relay)
  expect(entries()).toBe(before + 1)
  await waitFor(() => expect(screen.getByRole('dialog', { name: /deepseek-v4-pro/ })).toBeTruthy())
  expect(queries('account')).toEqual([])
})

test('the account page lays its strip under the day\'s calls on their one time axis, with the same legend, and reads the events once', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    await mountApp('/accounts/deepseek-b')
    await waitFor(() => expect(main().querySelector('.band--detail')).not.toBeNull())
    const strip = main().querySelector('.band--detail') as HTMLElement
    const track = strip.closest('.obars__track') as HTMLElement
    const room = strip.closest('.band-block')?.parentElement as HTMLElement
    const [start, end] = [parseFloat(room.style.marginLeft), 100 - parseFloat(room.style.marginRight)]
    const parts = [...strip.querySelectorAll<HTMLElement>('.band__hour')].map((e) => Number(e.style.flexGrow))
    const total = parts.reduce((a, b) => a + b, 0)
    const edges = parts.reduce<number[]>((list, n) => [...list, (list.at(-1) as number) + (n / total) * (end - start)], [start])
    const clock = [...main().querySelectorAll<HTMLElement>('.obars__tick.mono')].map((e) => (parseFloat(e.style.left) / 1200) * 100)
    expect(clock.length).toBeGreaterThanOrEqual(3)
    for (const x of clock) expect(Math.min(...edges.map((edge) => Math.abs(edge - x))), String(x)).toBeLessThan(0.1)
    expect([track.previousElementSibling?.className, track.nextElementSibling?.className]).toEqual(['obars__plot', 'obars__axis'])
    expect(main().querySelectorAll('.obars__axis')).toHaveLength(1)
    expect(main().querySelector('.band__ends')).toBeNull()
    expect(hours(strip).filter((h) => h === 'breaker').length).toBeGreaterThan(0)
    expect((await legend('状态')).names).toEqual(['有调用', '空闲', '冷却', '熔断', '凭据锁定', '没救回来'])
    expect(queries('events')).toHaveLength(1)
    await act(async () => void (await vi.advanceTimersByTimeAsync(30_500)))
    expect(queries('events')).toHaveLength(1)
  } finally {
    vi.useRealTimers()
  }
})

test('with no calls to draw, the strip of the account page stands alone and names the two ends of its day', async () => {
  await mountApp('/accounts/deepseek-b', { callsStats: async (q) => ({ ...(await world.callsStats(q)), groups: [] }) })
  await waitFor(() => expect(main().querySelector('.band--detail')).not.toBeNull())
  expect(main().querySelector('.obars')).toBeNull()
  const ends = [...main().querySelectorAll('.band__ends > .when')].map((e) => e.textContent)
  expect(ends).toEqual([expect.stringMatching(/^周. \d\d:\d\d$/), expect.stringMatching(/^今天 \d\d:\d\d$/)])
  expect((await legend('状态')).names[0]).toBe('有调用')
})

test('the account page says when there are more events than the band draws, and nothing of an answer marked partial', async () => {
  await mountApp('/accounts/deepseek-b', { events: async (q) => ({ ...(await world.events(q)), partial: true, total: 501 }) })
  await waitFor(() => expect(main().querySelector('.band--detail')).not.toBeNull())
  expect(main().querySelector('.band-limits')?.textContent).toBe('24 小时内的事超过 500 件，只画了最近 500 件')
  await leaveApp()
  await mountApp('/accounts/deepseek-b', { events: async (q) => ({ ...(await world.events(q)), partial: true }) })
  await waitFor(() => expect(main().querySelector('.band--detail')).not.toBeNull())
  expect(main().querySelector('.band-limits')).toBeNull()
})

test('an account page whose window is empty draws no strip and says nothing of the events, however they were answered', async () => {
  const empty: Partial<AdminApi> = { callsStats: async (q) => { const a = await world.callsStats(q); return { ...a, window: { ...a.window, from: a.window.to } } } }
  for (const events of [async (q) => ({ ...(await world.events(q)), partial: true, total: 501 }), () => Promise.reject({ code: 'ledger_failed', status: 503 })] as AdminApi['events'][]) {
    await mountApp('/accounts/glm-main', { ...empty, events })
    await settled()
    await waitFor(() => expect(main().textContent).toContain('这段时间没有账'))
    expect(main().querySelector('.band, .band-limits')).toBeNull()
    expect(within(main()).queryByRole('button', { name: '状态' })).toBeNull()
    expect(main().textContent).not.toMatch(/只画了最近|读取调用账本出错/)
    await leaveApp()
  }
})

test('opening the panel from a band and closing it leave the page where it is scrolled', async () => {
  const scrolled = vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  try {
    await mountApp('/accounts')
    await settled()
    await waitFor(() => expect(trigger('deepseek-b')).not.toBeNull())
    scrolled.mockClear()
    press(trigger('deepseek-b'))
    await tick()
    press(within(document.querySelector('.pop') as HTMLElement).getByRole('link', { name: '查看这件事' }))
    await waitFor(() => expect(screen.getByRole('dialog', { name: /deepseek-v4-pro/ })).toBeTruthy())
    await tick()
    expect(scrolled).not.toHaveBeenCalled()
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: '关闭' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await tick()
    expect(scrolled).not.toHaveBeenCalled()
  } finally {
    scrolled.mockRestore()
  }
})

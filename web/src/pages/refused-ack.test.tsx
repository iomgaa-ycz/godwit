import i18n from '../i18n'
import { act, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../data/contract'
import { recover } from '../data/poll'
import { createWorld } from '../mock/contract/world'
import { leaveApp, main, mountApp, queries, settled, where } from '../mock/harness'

vi.setConfig({ testTimeout: 30_000 })

const world = createWorld()
const KEY = 'godwit.refusedAck'
const [T1, T2, T3] = ['2026-12-15T05:21:32.640Z', '2026-12-16T01:02:11.209Z', '2026-12-17T07:59:00.000Z']

/** What the gateway refused, by key: over seven days, and over a shorter window where a test says so. A test that changes it reads the pages again. */
let refused: Partial<StatsGroup>[] = []
let shorter: Partial<StatsGroup>[] | undefined
beforeEach(() => {
  refused = [{ key: 'team-b', calls: 1, last_call_at: T2 }, { key: null, calls: 12, last_call_at: T1 }]
  shorter = undefined
})
afterEach(async () => {
  vi.restoreAllMocks()
  await leaveApp()
  window.localStorage.clear()
  window.dispatchEvent(new StorageEvent('storage', { key: null }))
})

const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
  const base = await world.callsStats(q as never)
  const of = (groups: Partial<StatsGroup>[]): CallsStatsView => ({ ...base, groups: groups.map((g) => ({ ...(base.total as unknown as StatsGroup), buckets: [], ...g })) as StatsGroup[] })
  if (q.dimension === 'project') return of([{ key: 'none', calls: 15, outcomes: { refused: 12, success: 3 } }, { key: 'alpha', calls: 7, outcomes: { success: 7 } }])
  return q.dimension === 'key_id' && q.outcome === 'refused' ? of(q.period === '7d' ? refused : (shorter ?? refused)) : base
}
/** The accounts that need a person are these; the rest of the pool is as it was. */
const needing = (...ids: string[]) => async () => {
  const all = await world.accounts()
  return { ...all, accounts: all.accounts.filter((a) => !a.needs_person || ids.includes(a.id)) }
}

const card = () => main().querySelector('.attn')
const lines = () => [...(card()?.querySelectorAll('.attn__row') ?? [])].map((r) => r.querySelector('.attn__body')?.textContent)
const badge = () => card()?.querySelector('.badge')?.textContent
const dismissals = () => [...main().querySelectorAll('button')].filter((b) => b.textContent === '知道了')
const head = () => main().querySelector('.dhead__actions') as HTMLElement
const button = () => within(head()).queryByRole('button', { name: '已看完，不再提醒' })
const label = () => within(head()).queryByRole('status')?.textContent
const kept = (): unknown => JSON.parse(window.localStorage.getItem(KEY) ?? 'null')
const again = () => act(() => recover())
const week = (calls: number, at: string) => ({ at, calls, windows: { '7d': calls } })
const choose = (period: string) => fireEvent.click(within(main()).getByRole('radio', { name: period }))
/** The keys the page of the refused calls lists, with their counts. */
const listed = () => [...(main().querySelector('.refused-by .lgroups')?.querySelectorAll('.lgroup') ?? [])].map((r) => ['.lgroup__text', '.lgroup__n'].map((part) => r.querySelector(part)?.textContent))

test('a line of refused calls goes when its own button is pressed, is remembered, and the counts of the ledger stay', async () => {
  await mountApp('/', { callsStats, accounts: needing('deepseek-a') })
  await settled()
  await waitFor(() => expect(badge()).toBe('3'))
  const none = () => within(main()).getByText('未报项目').closest('.ov-proj-row')
  const row = none()?.textContent
  expect(row).toContain('15')
  expect(dismissals().map((b) => b.getAttribute('aria-label'))).toEqual(['知道了：没认出 key 的被拒调用', '知道了：team-b 被拒的调用'])
  expect(dismissals().map((b) => b.previousElementSibling?.textContent)).toEqual(['看被拒的调用', '看被拒的调用'])
  fireEvent.click(dismissals()[0])
  expect([badge(), lines()]).toEqual(['2', [expect.stringContaining('deepseek-a'), 'team-b 的 1 个调用被拒']])
  expect(kept()).toEqual({ __unknown__: week(12, T1) })
  fireEvent.click(dismissals()[0])
  expect([badge(), lines(), dismissals()]).toEqual(['1', [expect.stringContaining('余额低')], []])
  expect(kept()).toEqual({ __unknown__: week(12, T1), 'team-b': week(1, T2) })
  expect(none()?.textContent).toBe(row)
  await leaveApp()
  await mountApp('/', { callsStats, accounts: needing('deepseek-a') })
  await settled()
  await waitFor(() => expect(badge()).toBe('1'))
  expect(none()?.textContent).toBe(row)
})

test('the card goes with its last line', async () => {
  await mountApp('/', { callsStats, accounts: needing() })
  await settled()
  await waitFor(() => expect(dismissals()).toHaveLength(2))
  for (const n of [1, 0]) {
    fireEvent.click(dismissals()[0])
    expect(dismissals()).toHaveLength(n)
  }
  expect(card()).toBeNull()
  expect(within(main()).getByText('最近的事')).toBeTruthy()
})

test('a line comes back when another call is refused, with a later end or at the very same moment, and stays away while old ones leave the window', async () => {
  await mountApp('/', { callsStats, accounts: needing() })
  await settled()
  await waitFor(() => expect(dismissals()).toHaveLength(2))
  fireEvent.click(dismissals()[0])
  fireEvent.click(dismissals()[0])
  refused = [{ key: null, calls: 5, last_call_at: T1 }, { key: 'team-b', calls: 1, last_call_at: T2 }]
  await again()
  expect(card()).toBeNull()
  refused = [{ key: null, calls: 13, last_call_at: T1 }, { key: 'team-b', calls: 1, last_call_at: T2 }]
  await again()
  await waitFor(() => expect(lines()).toEqual(['没认出 key 的 13 个调用被拒']))
  fireEvent.click(dismissals()[0])
  expect(card()).toBeNull()
  refused = [{ key: null, calls: 13, last_call_at: T1 }, { key: 'team-b', calls: 1, last_call_at: T3 }]
  await again()
  await waitFor(() => expect(lines()).toEqual(['team-b 的 1 个调用被拒']))
  expect(badge()).toBe('1')
})

test('a state that still holds has no such button and no mark hides it: a low balance and a locked credential stay', async () => {
  const marks = Object.fromEntries(['deepseek-a', 'codex-a'].map((id) => [id, { at: T3, calls: 99 }]))
  window.localStorage.setItem(KEY, JSON.stringify(marks))
  window.dispatchEvent(new StorageEvent('storage', { key: KEY }))
  await mountApp('/', { callsStats, accounts: needing('deepseek-a', 'codex-a') })
  await settled()
  await waitFor(() => expect(badge()).toBe('4'))
  fireEvent.click(within(card() as HTMLElement).getByRole('button', { name: '显示其余 1 项' }))
  const rows = [...(card()?.querySelectorAll('.attn__row') ?? [])]
  expect(rows.map((r) => [/余额低|凭据锁定|被拒/.exec(r.textContent ?? '')?.[0], within(r as HTMLElement).queryAllByRole('button', { name: /^知道了/ }).length])).toEqual([['凭据锁定', 0], ['余额低', 0], ['被拒', 1], ['被拒', 1]])
  fireEvent.click(dismissals()[0])
  fireEvent.click(dismissals()[0])
  expect([badge(), lines()]).toEqual(['2', [expect.stringContaining('凭据锁定'), expect.stringContaining('余额低')]])
})

test('the page of the refused calls marks every key it lists, the folded ones too; the home page then has none of them, and a later refusal brings both back', async () => {
  const many = Array.from({ length: 10 }, (_, i) => ({ key: `team-${i}`, calls: 10 - i, last_call_at: T1 }))
  refused = [...many, { key: null, calls: 12, last_call_at: T2 }, { key: 'quiet', calls: 0, last_call_at: null }]
  await mountApp('/calls/refused', { callsStats })
  await settled()
  const before = main().querySelector('.summary')?.textContent
  expect([button()?.className, label()]).toEqual([expect.stringContaining('btn--secondary'), undefined])
  expect(head().firstElementChild, 'it stands before the switch, which keeps its place').toBe(button())
  fireEvent.click(button() as HTMLElement)
  expect([button(), label()]).toEqual([null, '已标为已知'])
  expect(kept()).toEqual({ ...Object.fromEntries(many.map((g) => [g.key, week(g.calls, T1)])), __unknown__: week(12, T2) })
  expect(main().querySelector('.summary')?.textContent).toBe(before)
  expect(queries('callsStats').every((q) => q.outcome === 'refused'), 'marking asks the gateway for nothing').toBe(true)
  await leaveApp()
  await mountApp('/', { callsStats, accounts: needing() })
  await settled()
  await waitFor(() => expect(main().querySelector('.ov-proj-list')).not.toBeNull())
  expect(card()).toBeNull()
  refused = [{ key: 'team-3', calls: 8, last_call_at: T3 }]
  await again()
  await waitFor(() => expect(lines()).toEqual(['team-3 的 8 个调用被拒']))
  await leaveApp()
  await mountApp('/calls/refused', { callsStats })
  await settled()
  expect([button()?.textContent, label()]).toEqual(['已看完，不再提醒', undefined])
})

test('what was marked over the last day stays away on the home page over the week, which counts older calls up to the same moment; a later refusal brings it back', async () => {
  shorter = [{ key: 'team-b', calls: 3, last_call_at: T2 }]
  refused = [{ key: 'team-b', calls: 10, last_call_at: T2 }, { key: 'team-c', calls: 2, last_call_at: T1 }]
  await mountApp('/calls/refused?period=24h', { callsStats, accounts: needing() })
  await settled()
  fireEvent.click(button() as HTMLElement)
  expect([button(), label()]).toEqual([null, '已标为已知'])
  expect(kept()).toEqual({ 'team-b': { at: T2, calls: 3, windows: { 'last:24h': 3 } } })
  expect(within(main()).getByRole('link', { name: '调用记录' }).getAttribute('href')).toBe('/admin/calls')
  fireEvent.click(within(document.querySelector('nav') as HTMLElement).getByRole('link', { name: /^概览/ }))
  await waitFor(() => expect([where(), lines()], 'only the key whose calls ended before that day').toEqual(['/admin/', ['team-c 的 2 个调用被拒']]))
  fireEvent.click(dismissals()[0])
  expect(card()).toBeNull()
  expect(kept()).toEqual({ 'team-b': { at: T2, calls: 3, windows: { 'last:24h': 3 } }, 'team-c': week(2, T1) })
  refused = [{ key: 'team-b', calls: 11, last_call_at: T3 }, { key: 'team-c', calls: 2, last_call_at: T1 }]
  await again()
  await waitFor(() => expect(lines()).toEqual(['team-b 的 11 个调用被拒']))
})

test('the switch of the period brings no cleared line back, on either page; one more call at the same moment does, in the period that was cleared', async () => {
  shorter = [{ key: 'team-b', calls: 3, last_call_at: T2 }]
  refused = [{ key: 'team-b', calls: 10, last_call_at: T2 }, { key: 'team-c', calls: 2, last_call_at: T1 }]
  await mountApp('/?period=24h', { callsStats, accounts: needing() })
  await waitFor(() => expect(lines()).toEqual(['team-b 的 3 个调用被拒']))
  fireEvent.click(dismissals()[0])
  expect(card()).toBeNull()
  choose('过去 7 天')
  await waitFor(() => expect(lines()).toEqual(['team-c 的 2 个调用被拒']))
  fireEvent.click(dismissals()[0])
  shorter = [{ key: 'team-b', calls: 4, last_call_at: T2 }]
  await again()
  choose('过去 24 小时')
  await waitFor(() => expect(lines()).toEqual(['team-b 的 4 个调用被拒']))
  fireEvent.click(dismissals()[0])
  await leaveApp()
  await mountApp('/calls/refused?period=24h', { callsStats })
  await settled()
  expect(label()).toBe('已标为已知')
  choose('过去 7 天')
  await waitFor(() => expect(listed()).toEqual([['team-b', '10'], ['team-c', '2']]))
  expect([button(), label()]).toEqual([null, '已标为已知'])
})

test('a span that was marked stays marked when the page goes back to the week', async () => {
  shorter = [{ key: 'team-b', calls: 3, last_call_at: T2 }]
  refused = [{ key: 'team-b', calls: 10, last_call_at: T2 }]
  await mountApp(`/calls/refused?from=${Date.parse(T1)}&to=${Date.parse(T3)}`, { callsStats })
  await settled()
  fireEvent.click(button() as HTMLElement)
  expect(kept()).toEqual({ 'team-b': { at: T2, calls: 3, windows: {} } })
  fireEvent.click(within(head()).getByRole('button', { name: '清除时段' }))
  await waitFor(() => expect(listed()).toEqual([['team-b', '10']]))
  expect([button(), label()]).toEqual([null, '已标为已知'])
})

test('one key with a new refusal is enough for the button, and what was cleared on the home page is marked here', async () => {
  window.localStorage.setItem(KEY, JSON.stringify({ __unknown__: { at: T1, calls: 12 } }))
  window.dispatchEvent(new StorageEvent('storage', { key: KEY }))
  await mountApp('/calls/refused', { callsStats })
  await settled()
  expect([button()?.textContent, label()]).toEqual(['已看完，不再提醒', undefined])
  act(() => {
    window.localStorage.setItem(KEY, JSON.stringify({ __unknown__: { at: T1, calls: 12 }, 'team-b': { at: T2, calls: 1 } }))
    window.dispatchEvent(new StorageEvent('storage', { key: KEY }))
  })
  expect([button(), label()], 'another tab saw the rest').toEqual([null, '已标为已知'])
})

test('with nothing refused, a window that is not valid or counts that cannot be read there is nothing to mark', async () => {
  const from = Date.parse(T1)
  refused = []
  for (const [path, over] of [
    ['/calls/refused', { callsStats }],
    [`/calls/refused?from=${from}&to=${from - 1000}`, { callsStats }],
    ['/calls/refused', { callsStats: async (q: Record<string, unknown>) => (q.dimension === undefined ? Promise.reject({ code: 'ledger_failed', status: 503 }) : { ...(await callsStats(q)), groups: (await world.callsStats(q as never)).groups }) }],
  ] as const) {
    await mountApp(path, over as never)
    await settled()
    expect([button(), label()], path).toEqual([null, undefined])
    await leaveApp()
  }
})

test('a browser that keeps nothing still clears the lines of this page, and says nothing of it', async () => {
  const denied = () => {
    throw new DOMException('denied', 'SecurityError')
  }
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(denied)
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(denied)
  await mountApp('/', { callsStats, accounts: needing() })
  await settled()
  await waitFor(() => expect(dismissals()).toHaveLength(2))
  fireEvent.click(dismissals()[0])
  expect(lines()).toEqual(['team-b 的 1 个调用被拒'])
  fireEvent.click(dismissals()[0])
  expect(card()).toBeNull()
  await leaveApp()
  await mountApp('/calls/refused', { callsStats })
  await settled()
  expect(label()).toBe('已标为已知')
})

test('both pages say it in English, and a hint tells when the line comes back', async () => {
  await i18n.changeLanguage('en')
  try {
    await mountApp('/', { callsStats, accounts: needing() })
    await waitFor(() => expect(within(main()).getAllByRole('button', { name: /^Dismiss: / })).toHaveLength(2))
    const [first, second] = within(main()).getAllByRole('button', { name: /^Dismiss: / })
    expect([first, second].map((b) => [b.textContent, b.getAttribute('aria-label')])).toEqual([['Dismiss', 'Dismiss: refused calls with an unrecognized key'], ['Dismiss', 'Dismiss: refused calls with key team-b']])
    fireEvent.focus(first)
    await waitFor(() => expect(document.querySelector('[role="tooltip"]')?.textContent).toBe('Comes back when another call is refused'))
    await leaveApp()
    await mountApp('/calls/refused', { callsStats })
    fireEvent.click(await within(main()).findByRole('button', { name: 'Mark reviewed' }))
    expect(label()).toBe('Marked reviewed')
  } finally {
    await i18n.changeLanguage('zh-CN')
  }
})

import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../../data/contract'
import { recover } from '../../data/poll'
import { createWorld, worldNow } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, settled, where } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const refused = await world.callsStats({ outcome: 'refused', period: '7d' })
const required = await world.callsStats({ outcome: 'refused', code: 'project_required', period: '7d' } as never)

const withGroups = (key: 'key_id' | 'declared_project', groups: Partial<StatsGroup>[]) => async (q: Record<string, unknown>): Promise<CallsStatsView> => {
  const base = await world.callsStats(q as never)
  if (q.dimension !== key) return base
  return { ...base, groups: groups.map((g) => ({ ...(base.total as unknown as StatsGroup), buckets: [], ...g })) as StatsGroup[] }
}

test('the head holds the refused calls, the ones that named a project the key may not report, and the keys involved', async () => {
  await mountApp('/calls/refused')
  await settled()
  const asked = queries('callsStats')
  expect(asked.some((q) => q.outcome === 'refused' && q.dimension === undefined && q.code === undefined)).toBe(true)
  expect(asked.some((q) => q.outcome === 'refused' && q.code === 'project_not_allowed')).toBe(true)
  expect(asked.some((q) => q.outcome === 'refused' && q.dimension === 'key_id')).toBe(true)
  expect(asked.some((q) => q.outcome === 'refused' && q.dimension === 'declared_project')).toBe(true)
  expect(main().textContent).toContain(String(refused.total.calls))
  expect(main().textContent).not.toContain('没报项目的调用')
})

test('a window narrowed to a span is named with its day, today too', async () => {
  const half = 1_800_000
  for (const [from, day] of [[worldNow, '今天'], [worldNow - 2 * 86_400_000, '周.']] as const) {
    await mountApp(`/calls/refused?from=${from}&to=${from + half}`)
    await waitFor(() => expect(main().querySelector('.period__span')?.textContent).toMatch(new RegExp(`^${day} \\d\\d:\\d\\d–\\d\\d:\\d\\d$`)))
    await leaveApp()
  }
})

const counts = () => [...main().querySelectorAll('.summary__item')].map((el) => [el.querySelector('dt')?.textContent, el.querySelector('a')?.getAttribute('href') ?? null])

test('the four counts read in order: refused, named no project, named one the key may not report, keys; the second opens the calls the gateway asked a project of', async () => {
  await mountApp('/calls/refused', { callsStats: async (q) => { const a = await world.callsStats(q as never); return q.code === 'project_required' ? { ...a, total: { ...a.total, calls: 5 } } : a } })
  await settled()
  expect(queries('callsStats').some((q) => q.outcome === 'refused' && q.code === 'project_required' && q.dimension === undefined)).toBe(true)
  expect(counts().map(([label]) => label)).toEqual(['被拒的调用', '因没报项目被拒', '报了不许报的项目', '涉及的 key'])
  expect(main().querySelectorAll('.summary__item')[1].querySelector('dd')?.textContent).toBe('5')
  expect(counts()[1][1]).toMatch(/outcome=refused.*code=project_required|code=project_required.*outcome=refused/)
})

test('the count of calls that named no project says which refusals it leaves out', async () => {
  await mountApp('/calls/refused')
  await settled()
  const term = main().querySelectorAll('.summary__item')[1].querySelector('dt .term') as HTMLElement
  fireEvent.focus(term)
  expect((await screen.findByRole('tooltip')).textContent).toContain('没认出 key 的调用不算在内')
})

test('one note over the counts when a later read of one of them fails, and the window with no ledger keeps its words under a failed read too', async () => {
  let failing = false
  await mountApp('/calls/refused', { callsStats: async (q) => (failing && q.code === 'project_required' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never)) })
  await settled()
  failing = true
  await act(() => recover())
  await waitFor(() => expect(main().querySelector(':scope .page > .empty-line')?.textContent).toContain('读取调用账本出错'))
  expect(main().querySelectorAll('.page > .empty-line')).toHaveLength(1)
  expect(main().querySelectorAll('.summary__item')[1].querySelector('dd')?.textContent).toBe(String(required.total.calls))
  await leaveApp()
  failing = false
  await mountApp('/calls/refused', { callsStats: async (q) => { if (failing) throw { code: 'ledger_failed', status: 503 }; const a = await world.callsStats(q as never); return { ...a, window: { ...a.window, to: a.window.from } } } })
  await waitFor(() => expect(main().textContent).toContain('这段时间没有账'))
  failing = true
  await act(() => recover())
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().textContent).toContain('这段时间没有账')
})

test('the rows are the refused calls of the window', async () => {
  await mountApp('/calls/refused')
  await settled()
  const rows = queries('calls').filter((q) => q.limit === 100)
  expect(rows[0]).toMatchObject({ outcome: 'refused' })
  expect(rows[0]).not.toHaveProperty('segment')
})

test('the group of calls that named no project is not on the page, only the projects that were named have rows, and the panel goes when nothing was named', async () => {
  await mountApp('/calls/refused', { callsStats: withGroups('declared_project', [{ key: 'none', calls: 3 }, { key: 'ghost', calls: 2 }]) })
  await settled()
  const panel = screen.getByText('按报的项目').closest('section') as HTMLElement
  const rows = within(panel).getAllByRole('link')
  expect(rows.map((r) => r.querySelector('.lgroup__text')?.textContent)).toEqual(['ghost'])
  expect(rows[0].getAttribute('href')).toContain('declared_project=ghost')
  expect(panel.textContent).not.toMatch(/未报项目|没报项目/)
  expect([...main().querySelectorAll('a')].some((a) => (a.getAttribute('href') ?? '').includes('declared_project=none'))).toBe(false)
  await leaveApp()
  await mountApp('/calls/refused', { callsStats: withGroups('declared_project', [{ key: 'none', calls: 3 }]) })
  await settled()
  expect(screen.queryByText('按报的项目')).toBeNull()
  expect(screen.getByText('按 key')).toBeTruthy()
})

test('a window with no refused call says so once, in the list', async () => {
  const none = async (q: Record<string, unknown>) => { const a = await world.callsStats(q as never); return { ...a, total: { ...a.total, calls: 0 }, ...(a.groups ? { groups: [] } : {}) } }
  await mountApp('/calls/refused', { callsStats: none, calls: async (q) => ({ ...(await world.calls(q)), rows: [], total: 0 }) })
  await settled()
  expect(main().textContent?.split('这段时间没有被拒的调用')).toHaveLength(2)
  expect(screen.queryByText('按 key')).toBeNull()
})

test('an unrecognized key has no link back, and a key with several refusals is one row', async () => {
  await mountApp('/calls/refused', { callsStats: withGroups('key_id', [{ key: null, calls: 4 }, { key: 'team-a', calls: 9 }]) })
  await settled()
  const panel = screen.getByText('按 key').closest('section') as HTMLElement
  expect([...panel.querySelectorAll('.lgroup__text')].map((n) => n.textContent)).toEqual(['team-a', '没认出 key'])
  expect(within(panel).getAllByRole('link')).toHaveLength(1)
  expect(within(panel).getByRole('link').getAttribute('href')).toContain('key_id=team-a')
})

test('the eight keys with the most refusals show and the rest fold with their count; the shares are of all of them', async () => {
  const groups = Array.from({ length: 10 }, (_, i) => ({ key: `team-${i}`, calls: i === 0 ? 50 : 10 - i }))
  await mountApp('/calls/refused', { callsStats: withGroups('key_id', groups) })
  await settled()
  const panel = screen.getByText('按 key').closest('section') as HTMLElement
  const texts = (cls: string) => [...panel.querySelectorAll(`.lgroups > .lgroups__list ${cls}`)].map((n) => n.textContent)
  expect(texts('.lgroup__text')).toEqual(groups.slice(0, 8).map((g) => g.key))
  expect(texts('.lgroup__pct')[0]).toBe('52.6%')
  expect(within(panel).getByText('另外 2 组').closest('details')?.querySelector('summary')?.textContent).toBe('另外 2 组3')
  expect(panel.querySelector('.lgroups--lost')).toBeNull()
})

test('a window that covers nothing says so and asks for no rows', async () => {
  const from = Date.UTC(2026, 11, 16, 6)
  await mountApp(`/calls/refused?from=${from}&to=${from - 1000}`)
  expect(await screen.findByText('时间窗不对：起点要早于终点，也不能在将来')).toBeTruthy()
  expect(queries('callsStats')).toEqual([])
})

test('the keys involved do not count the calls no key could be named for, and only the refused rows are asked', async () => {
  await mountApp('/calls/refused', { callsStats: withGroups('key_id', [{ key: null, calls: 4 }, { key: 'team-a', calls: 9 }]) })
  await settled()
  const involved = within(main()).getByText('涉及的 key').closest('div') as HTMLElement
  expect(involved.textContent).toContain('1')
  expect(queries('calls').every((q) => q.outcome === 'refused' || q.segment === 'running')).toBe(true)
  expect(queries('callsStats').every((q) => q.outcome === 'refused')).toBe(true)
})

test('a page beyond the last one says there is no such page and leads back to the first, with no empty table', async () => {
  await mountApp('/calls/refused?page=99')
  await settled()
  expect(await screen.findByText('没有这一页')).toBeTruthy()
  expect(main().querySelector('table')).toBeNull()
  expect(main().querySelector('.pager')).toBeNull()
  const back = within(main()).getByRole('link', { name: '回到第一页' })
  expect(back.getAttribute('href')).not.toContain('page=')
})

test('the count of calls that named a project the key may not report says why it could not be read, not a placeholder', async () => {
  const failing = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    if (q.code === 'project_not_allowed') throw { code: 'bad_request', status: 400 }
    return world.callsStats(q as never)
  }
  await mountApp('/calls/refused', { callsStats: failing })
  await settled()
  await waitFor(() => expect(main().textContent).toContain('请求没被网关接受'))
  expect(where()).toContain('/calls/refused')
})

test('the same count, failing in a way that can be tried again, offers a retry that stays on the page and reads it again', async () => {
  let broken = true
  const flaky = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    if (broken && q.code === 'project_not_allowed') throw { code: 'ledger_failed', status: 503 }
    return world.callsStats(q as never)
  }
  await mountApp('/calls/refused', { callsStats: flaky })
  await settled()
  const again = await within(main()).findByRole('button', { name: '重试' })
  expect(again.closest('a')).toBeNull()
  broken = false
  fireEvent.click(again)
  await waitFor(() => expect(within(main()).queryByRole('button', { name: '重试' })).toBeNull())
  expect(where()).toContain('/calls/refused')
})

test('a key count that cannot be read says why with a retry in the head, and is a dots mark only while it is still being read', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  await mountApp('/calls/refused', { callsStats: async (q) => (q.dimension === 'key_id' ? (await gate, world.callsStats(q as never)) : world.callsStats(q as never)) })
  const keys = (): Element | undefined => [...main().querySelectorAll('.summary__item')].find((el) => el.querySelector('dt')?.textContent === '涉及的 key')
  await waitFor(() => expect(keys()?.querySelector('dd')?.textContent).toBe('…'))
  release()
  await leaveApp()
  await mountApp('/calls/refused', { callsStats: async (q) => (q.dimension === 'key_id' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never)) })
  await settled()
  await waitFor(() => expect(keys()?.querySelector('dd')?.textContent).toContain('读取调用账本出错'))
  expect(within(keys() as HTMLElement).getByRole('button', { name: '重试' })).toBeTruthy()
})

test.each([
  ['', { period: '7d' }],
  ['&range=24h', { period: '7d' }],
  [`&from=${Date.parse('2026-11-01T00:00:00Z')}&to=${Date.parse('2026-11-02T00:00:00Z')}`, { start_time: '2026-11-01T00:00:00.000Z', end_time: '2026-11-02T00:00:00.000Z' }],
])('an address with the whole ledger%s reads its rows over the window its counts read', async (extra, win) => {
  await mountApp(`/calls/refused?period=all${extra}`)
  await settled()
  expect(new Set(queries('callsStats').map((q) => JSON.stringify({ period: q.period, start_time: q.start_time, end_time: q.end_time })))).toEqual(new Set([JSON.stringify({ period: undefined, start_time: undefined, end_time: undefined, ...win })]))
  expect(queries('calls').filter((q) => q.limit === 100)).toEqual([{ outcome: 'refused', ...win, limit: 100 }])
})

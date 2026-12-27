import '../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, search, settled } from '../../mock/harness'
import { router } from '../../app/router'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()

const projects = (groups: Partial<StatsGroup>[]) => async (q: Record<string, unknown>): Promise<CallsStatsView> => {
  const base = await world.callsStats(q as never)
  if (q.dimension !== 'project') return base
  return { ...base, groups: groups.map((g) => ({ ...(base.total as unknown as StatsGroup), buckets: [], ...g })) as StatsGroup[] }
}
const row = (name: string) => within(main()).getByText(name).closest('tr') as HTMLElement

test('the home page shows the project table, the line of now and the recent events', async () => {
  await mountApp('/')
  await settled()
  await waitFor(() => expect(main().querySelector('table')).not.toBeNull())
  expect(main().textContent).toContain('此刻')
  expect(main().textContent).toContain('最近的事')
  expect(Object.keys(queries('callsStats')).length).toBeGreaterThan(0)
  expect(queries('callsStats').some((q) => q.dimension === 'project')).toBe(true)
})

test('the no-project row counts every call of the group, refused ones included', async () => {
  await mountApp('/', { callsStats: projects([{ key: 'none', calls: 5, outcomes: { refused: 3, success: 2 } }, { key: 'alpha', calls: 7, outcomes: { success: 7 } }]) })
  await settled()
  const none = await waitFor(() => row('未报项目'))
  expect(none.querySelector('.home-c-calls')?.textContent).toBe('5')
  expect(none.textContent).toContain('3')
})

test('a project name that cannot be a path segment links through the name query, and the others through the path', async () => {
  await mountApp('/', { callsStats: projects([{ key: 'a/b', calls: 4, outcomes: {} }, { key: 'by-name', calls: 3, outcomes: {} }, { key: 'smoke-a', calls: 2, outcomes: {} }, { key: 'a.b', calls: 1, outcomes: {} }]) })
  await settled()
  const hrefOf = (name: string): string => (row(name).querySelector('a.table__row-link, a') as HTMLAnchorElement).getAttribute('href') ?? ''
  await waitFor(() => expect(row('smoke-a')).toBeTruthy())
  expect(hrefOf('smoke-a')).toBe('/admin/projects/smoke-a')
  expect(hrefOf('a/b')).toBe('/admin/projects/by-name?name=a%2Fb')
  expect(hrefOf('by-name')).toBe('/admin/projects/by-name?name=by-name')
  expect(hrefOf('a.b')).toBe('/admin/projects/by-name?name=a.b')
})

test('opening a project with a special name lands on the page of that very name', async () => {
  await mountApp('/', { callsStats: projects([{ key: 'a/b', calls: 4, outcomes: {} }]) })
  await settled()
  await waitFor(() => expect(row('a/b')).toBeTruthy())
  fireEvent.click(row('a/b').querySelector('a') as HTMLElement)
  await waitFor(() => expect(router.state.location.pathname).toBe('/projects/by-name'))
  expect(search()).toMatchObject({ name: 'a/b' })
  await waitFor(() => expect(queries('callsStats').some((q) => q.project === 'a/b')).toBe(true))
  expect(screen.getAllByText('a/b').length).toBeGreaterThan(0)
})

test('keys whose calls were refused are asked for by the window and shown as one line each', async () => {
  await mountApp('/')
  await settled()
  const asked = queries('callsStats')
  expect(asked.some((q) => q.outcome === 'refused' && q.dimension === 'key_id')).toBe(true)
})

test('the window of the page is the one the stats are asked for', async () => {
  await mountApp('/?period=24h')
  await settled()
  expect(queries('callsStats').find((q) => q.dimension === 'project')).toMatchObject({ period: 'last:24h' })
})

test('a hand-made window that ends before it starts asks for nothing and says so', async () => {
  const at = Date.UTC(2026, 11, 16, 6)
  await mountApp(`/?from=${at}&to=${at - 1000}`)
  expect(await screen.findByText('时间窗不对：起点要早于终点，也不能在将来')).toBeTruthy()
  expect(queries('callsStats')).toEqual([])
})

const down = (code: string, status: number) => (): Promise<never> => Promise.reject({ code, status })

test('an accounts read that fails is told in the card of what needs you, with the reason, and only the real rows are counted', async () => {
  await mountApp('/', { accounts: down('bad_request', 400) })
  await settled()
  const card = await waitFor(() => {
    const el = main().querySelector('.attn')
    expect(el).not.toBeNull()
    return el as HTMLElement
  })
  expect(card.textContent).toContain('账号状态没读到')
  expect(card.textContent).toContain('请求没被网关接受')
  const rows = card.querySelectorAll('.attn__row').length
  expect(card.querySelector('.badge')?.textContent).toBe(String(rows - 1))
  expect(card.textContent).not.toContain('被拒的调用没读到')
})

test('a refused-calls read that fails is told in the card with a retry that reads it again', async () => {
  let broken = true
  await mountApp('/', { callsStats: async (q) => (broken && q.outcome === 'refused' && q.dimension === 'key_id' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never)) })
  await settled()
  const card = await waitFor(() => {
    const el = main().querySelector('.attn')
    expect(el?.textContent).toContain('被拒的调用没读到')
    return el as HTMLElement
  })
  expect(card.textContent).toContain('读取调用账本出错')
  expect(card.textContent).not.toContain('账号状态没读到')
  broken = false
  fireEvent.click(within(card).getByRole('button', { name: '重试' }))
  await waitFor(() => expect(main().textContent).not.toContain('被拒的调用没读到'))
})

test('when both reads answer, the card says nothing about unread sources', async () => {
  await mountApp('/')
  await settled()
  await waitFor(() => expect(main().querySelector('table')).not.toBeNull())
  expect(main().textContent).not.toContain('没读到')
})

test('a window asked for as range=24h is called the last 24 hours in the words of the page, as it is in the request', async () => {
  await mountApp('/?range=24h')
  await settled()
  expect(queries('callsStats').find((q) => q.dimension === 'project')).toMatchObject({ period: 'last:24h' })
  await waitFor(() => expect(main().querySelector('.trend')?.getAttribute('aria-label')).toContain('过去 24 小时'))
})

test('the trends of the projects are calm lines under one word; a press on one opens its figures, with the times that lost calls, and not the project', async () => {
  await mountApp('/')
  await settled()
  const red = () => main().querySelectorAll('.trend__dot--lost, .lostdot').length
  await waitFor(() => expect(main().querySelector('.trend')).not.toBeNull())
  expect([main().querySelector('th.home-c-trend')?.textContent, red()]).toEqual(['走势', 0])
  const lossy = main().querySelector('.home-loss__n')?.closest('tr') as HTMLElement
  fireEvent.click(lossy.querySelector('button.trend') as HTMLElement)
  const card = screen.getByRole('dialog', { name: /过去 7 天的调用走势$/ })
  expect(card.textContent).toMatch(/^走势 · 7 天.*最忙.*没救回来/)
  expect(card.querySelectorAll('.lostdot').length).toBeGreaterThan(0)
  expect(red()).toBe(card.querySelectorAll('.lostdot').length)
  expect(router.state.location.pathname).toBe('/')
})

test('the lost calls of a project are a count and, in a slot of its own, their share; a zero leaves the slot empty', async () => {
  const none = { first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 }
  await mountApp('/', {
    callsStats: projects([
      { key: 'alpha', calls: 1000, segments: { ...none, first_try: 938, not_recovered: 62 } },
      { key: 'beta', calls: 7, segments: { ...none, first_try: 7 } },
    ]),
  })
  await settled()
  await waitFor(() => expect(row('alpha')).toBeTruthy())
  const loss = (name: string) => [...((row(name) as HTMLElement).querySelector('.home-loss')?.children ?? [])].map((x) => x.textContent)
  expect([loss('alpha'), loss('beta')]).toEqual([['62', '6.2%'], ['0', '']])
})

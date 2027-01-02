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
const recentRow = (name: string) => within(main().querySelector('.ov-proj-list') as HTMLElement).getByText(name).closest('.ov-proj-row') as HTMLElement
const listRow = (name: string) => within(main().querySelector('.plist-rows') as HTMLElement).getByText(name).closest('.plist-row') as HTMLElement

test('the overview page shows the hero curve, live ring, recent projects, and recent events', async () => {
  await mountApp('/')
  await settled()
  await waitFor(() => expect(main().querySelector('.ov-proj-list')).not.toBeNull())
  expect(main().querySelector('.ov-hero')).not.toBeNull()
  expect(main().querySelector('.ov-live .lring')).not.toBeNull()
  expect(main().textContent).toContain('在途')
  expect(main().textContent).toContain('排队')
  expect(main().textContent).toContain('交付率')
  expect(main().textContent).toContain('近期项目')
  expect(main().textContent).toContain('最近的事')
  expect(queries('callsStats').some((q) => q.dimension === 'project')).toBe(true)
})

test('the no-project row on /projects counts every call of the group, refused ones included', async () => {
  await mountApp('/projects', {
    callsStats: projects([
      { key: 'none', calls: 5, outcomes: { refused: 3, success: 2 } },
      { key: 'alpha', calls: 7, outcomes: { success: 7 } },
    ]),
  })
  await settled()
  const none = await waitFor(() => listRow('未报项目'))
  expect(none.querySelector('.plist-row__mval')?.textContent).toBe('5')
  expect(none.textContent).toContain('3')
})

test('a project name that cannot be a path segment links through the name query, and the others through the path', async () => {
  await mountApp('/', {
    callsStats: projects([
      { key: 'a/b', calls: 4, outcomes: {} },
      { key: 'by-name', calls: 3, outcomes: {} },
      { key: 'smoke-a', calls: 2, outcomes: {} },
      { key: 'a.b', calls: 1, outcomes: {} },
    ]),
  })
  await settled()
  const hrefOf = (name: string): string => (recentRow(name).querySelector('a') as HTMLAnchorElement).getAttribute('href') ?? ''
  await waitFor(() => expect(recentRow('smoke-a')).toBeTruthy())
  expect(hrefOf('smoke-a')).toBe('/admin/projects/smoke-a')
  expect(hrefOf('a/b')).toBe('/admin/projects/by-name?name=a%2Fb')
  expect(hrefOf('by-name')).toBe('/admin/projects/by-name?name=by-name')
  expect(hrefOf('a.b')).toBe('/admin/projects/by-name?name=a.b')
})

test('opening a project with a special name lands on the page of that very name', async () => {
  await mountApp('/', { callsStats: projects([{ key: 'a/b', calls: 4, outcomes: {} }]) })
  await settled()
  await waitFor(() => expect(recentRow('a/b')).toBeTruthy())
  fireEvent.click(recentRow('a/b').querySelector('a') as HTMLElement)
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
  expect(within(main()).getAllByRole('tab')[0].textContent).toBe(`要你处理${rows - 1}`)
  expect(card.textContent).not.toContain('被拒的调用没读到')
})

test('a refused-calls read that fails is told in the card with a retry that reads it again', async () => {
  let broken = true
  await mountApp('/', {
    callsStats: async (q) =>
      broken && q.outcome === 'refused' && q.dimension === 'key_id' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never),
  })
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
  await waitFor(() => expect(main().querySelector('.ov-proj-list')).not.toBeNull())
  expect(main().textContent).not.toContain('没读到')
})

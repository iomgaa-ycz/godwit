import '../../i18n'
import { act, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../../data/contract'
import { countBuckets } from '../../data/views/accounts'
import { CONFIG } from '../../mock/contract/samples'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.unstubAllGlobals()
  await leaveApp()
})

const world = createWorld()

const projects = (names: string[]) => async (q: Record<string, unknown>): Promise<CallsStatsView> => {
  const base = await world.callsStats(q as never)
  if (q.dimension !== 'project') return base
  return { ...base, groups: names.map((key) => ({ ...(base.total as unknown as StatsGroup), key, calls: 4, outcomes: { success: 4 }, buckets: [] })) as StatsGroup[] }
}
const bare = { config: async () => ({ ...CONFIG, projects: [] }) }
const running = (names: string[]) => async () => ({ ...(await world.status()), running_projects: names })
const rows = () => [...main().querySelectorAll('.plist-row')]
const names = (): string[] => [...main().querySelectorAll('.plist-row .pname')].map((el) => el.textContent ?? '')
const states = (): number => main().querySelectorAll('.pstate').length
const rowMetrics = (row: number): { name: string | null; state: string | null; calls: string | null } => {
  const el = rows()[row]
  return {
    name: el?.querySelector('.pname')?.textContent ?? null,
    state: el?.querySelector('.pstate')?.textContent ?? null,
    calls: el?.querySelector('.plist-row__mval')?.textContent ?? null,
  }
}

const polled = { liveStream: () => Promise.reject({ code: 'live_unavailable', status: 503 }) }
const nums = () => [...main().querySelectorAll('.ov-inst__num')].map((el) => el.textContent)

test('overview hero shows the requests and what of them was refused, and the live bar leads to running, queued and accounts', async () => {
  await mountApp('/?period=7d', polled)
  const [status, stats] = [await world.status(), (await world.callsStats({ period: 'last:7d' } as never)).total]
  await waitFor(() => expect(nums()).toEqual([String(status.in_flight), String(status.queued), '–', `${status.accounts.callable} / ${status.accounts.total}`]))
  expect([...main().querySelectorAll('.ov-inst__num a')].map((a) => a.getAttribute('href'))).toEqual(['/admin/calls?result=running', '/admin/calls?result=running&phase=queued', '/admin/accounts'])
  const requests = main().querySelector('.ov-kpi') as HTMLElement
  expect(requests.querySelector('.display-40')?.textContent).toBe(String(stats.calls))
  expect(requests.querySelector('.ov-kpi__refused')?.textContent).toBe(`含 ${stats.outcomes.refused} 次被拒`)
})

test('overview counts a normal but non-callable account as resting rather than usable', async () => {
  const base = await world.accounts()
  const rows = [
    { ...base.accounts[0], id: 'ok-1', state: 'normal' as const, needs_person: false, callable: true },
    { ...base.accounts[0], id: 'cool-404', state: 'normal' as const, needs_person: false, callable: false },
  ]
  await mountApp('/', { ...polled, accounts: async () => ({ ...base, accounts: rows }) })
  await waitFor(() => expect(nums()[3]).toBe('1 / 2'))
  expect(main().querySelector('.ov-live')?.textContent).toContain('1 恢复中')
})

test('a status read that fails leaves dashes in the live bar while hero metrics stay', async () => {
  await mountApp('/', { ...polled, status: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  const { accounts } = await world.accounts()
  expect(nums()).toEqual(['—', '—', '–', `${countBuckets(accounts).normal} / ${accounts.length}`])
  expect(main().querySelector('.ov-kpis')?.textContent).not.toContain('—')
})

test('a callsStats read that fails leaves dashes in hero KPIs while the live bar stays', async () => {
  await mountApp('/', { ...polled, callsStats: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(nums()[0]).toMatch(/^\d+$/))
  expect([...main().querySelectorAll('.ov-kpis .display-40')].map((el) => el.textContent)).toEqual(['—', '—'])
})

test('on /projects, past ten projects the rest folds; a project running now is never folded, and the fold says how many lost calls', async () => {
  const many = Array.from({ length: 14 }, (_, i) => `p-${String(i).padStart(2, '0')}`)
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const answer = await projects(many)(q)
    if (q.dimension !== 'project') return answer
    return { ...answer, groups: answer.groups?.map((g, i) => ({ ...g, calls: 100 - i, segments: { ...g.segments, not_recovered: i === 11 ? 2 : 0 } })) }
  }
  await mountApp('/projects', { ...bare, callsStats, status: running(['p-13']) })
  await waitFor(() => expect(names()).toEqual([...many.slice(0, 10), 'p-13']))
  fireEvent.click(within(main()).getByRole('button', { name: '展开其余 3 个项目（其中 1 个有没救回来的调用）' }))
  expect(names()).toEqual(many)
  fireEvent.click(within(main()).getByRole('button', { name: '收起' }))
  expect(names()).toHaveLength(11)
})

test('on /projects, a status that fails is told with retry, table still lists projects without state word, and retry fills in running state', async () => {
  let broken = true
  const status = async () => (broken ? Promise.reject({ code: 'ledger_failed', status: 503 }) : running(['alpha', 'zeta'])())
  await mountApp('/projects', { ...bare, callsStats: projects(['alpha', 'beta']), status })
  await waitFor(() => expect(rows()).toHaveLength(2))
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(states()).toBe(0)
  broken = false
  fireEvent.click(within(main()).getByRole('button', { name: '重试' }))
  await waitFor(() => expect(rows()).toHaveLength(3))
  expect(states()).toBe(3)
  expect(main().textContent).toContain('zeta')
})

test('on /projects, a project the configuration names has a row with no calls and its state word', async () => {
  const config = async () => ({ ...CONFIG, projects: ['alpha', 'quiet-one'].map((name) => ({ ...CONFIG.projects[0], name })) })
  await mountApp('/projects', { config, callsStats: projects(['alpha']), status: running([]) })
  await waitFor(() => expect(names()).toEqual(['alpha', 'quiet-one']))
  expect(rowMetrics(1)).toEqual({ name: 'quiet-one', state: '没在跑', calls: '0' })
})

test('on /projects, a narrow screen keeps the name, state, calls, and delivery rate in each roomy row', async () => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 767px)', media: query, addEventListener() {}, removeEventListener() {} }))
  await mountApp('/projects', { ...bare, callsStats: projects(['alpha', 'beta']), status: running(['alpha']) })
  await waitFor(() => expect(states()).toBe(2))
  expect(rows().map((r) => `${r.querySelector('.pname')?.textContent}${r.querySelector('.pstate')?.textContent}`)).toEqual(['alpha在跑', 'beta没在跑'])
  expect(rows()[0]?.textContent).toContain('调用')
  expect(rows()[0]?.textContent).toContain('交付率')
})

test('on /projects, a group made only of refusals stays when configured and drops when unconfigured', async () => {
  const config = async () => ({ ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'eval' }] })
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const base = await world.callsStats(q as never)
    if (q.dimension !== 'project') return base
    const group = (key: string, calls: number) => ({ ...(base.total as unknown as StatsGroup), key, calls, outcomes: { refused: calls }, buckets: [] }) as StatsGroup
    return { ...base, groups: [group('eval', 4), group('ghost', 3)] }
  }
  await mountApp('/projects', { config, callsStats, status: running([]) })
  await waitFor(() => expect(rows()).toHaveLength(1))
  expect(rowMetrics(0).name).toBe('eval')
  expect(rowMetrics(0).calls).toBe('4')
})

test('on /projects, a window with no ledger keeps its words though the configuration names projects', async () => {
  const config = async () => ({ ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'quiet-one' }] })
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const base = await world.callsStats(q as never)
    return { ...base, groups: [], window: { ...base.window, from: base.window.to } }
  }
  await mountApp('/projects', { config, callsStats, status: running([]) })
  await waitFor(() => expect(main().textContent).toContain('这段时间没有账'))
  await waitFor(() => expect(queries('config')).toHaveLength(1))
  await act(async () => {})
  expect(names()).toEqual([])
})

test('on /projects, a configuration still being read keeps the list from saying empty, then lists the configured project', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  const config = async () => (await gate, { ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'quiet-one' }] })
  let answered = false
  const callsStats = async (q: Record<string, unknown>) => {
    const answer = await projects([])(q)
    answered ||= q.dimension === 'project'
    return answer
  }
  await mountApp('/projects', { config, callsStats, status: running([]) })
  await waitFor(() => expect(answered).toBe(true))
  await act(async () => {})
  expect(main().textContent).toContain('正在读取')
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  release()
  await waitFor(() => expect(rowMetrics(0)).toEqual({ name: 'quiet-one', state: '没在跑', calls: '0' }))
})

test('on /projects, a statistics read that fails shows the block as unread, not empty', async () => {
  await mountApp('/projects', {
    callsStats: async (q) => (q.dimension === 'project' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never)),
  })
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(rows()).toHaveLength(0)
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
})

test('on /projects, empty statistics with unread status wait for status and then list running projects or report status failure', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  const none = async (q: Record<string, unknown>): Promise<CallsStatsView> => ({ ...(await world.callsStats(q as never)), groups: [] })
  await mountApp('/projects', { ...bare, callsStats: none, status: async () => (await gate, running(['zeta'])()) })
  await waitFor(() => expect(main().textContent).toContain('正在读取'))
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  release()
  await waitFor(() => expect(names()).toContain('zeta'))
  await leaveApp()
  await mountApp('/projects', { ...bare, callsStats: none, status: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  expect(within(main()).getAllByRole('button', { name: '重试' })).toHaveLength(1)
})

test('on /projects, when status is still reading, rows from statistics render without false state words', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  await mountApp('/projects', { ...bare, callsStats: projects(['alpha']), status: async () => (await gate, running(['alpha'])()) })
  await waitFor(() => expect(names()).toEqual(['alpha']))
  expect(states()).toBe(0)
  release()
  await waitFor(() => expect(states()).toBe(1))
})

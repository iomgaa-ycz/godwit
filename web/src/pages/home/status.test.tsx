import '../../i18n'
import { act, fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../../data/contract'
import { CONFIG } from '../../mock/contract/samples'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.unstubAllGlobals()
  await leaveApp()
})

const world = createWorld()

const items = () => [...main().querySelectorAll('.home-now .summary__item')]
/** The six figures of the strip, without the line under them. */
const figures = (): (string | undefined)[] => items().map((i) => i.querySelector('.summary__value')?.firstElementChild?.textContent ?? undefined)

test('the strip counts now and the window in six equal cells, a stronger line between the two; a count opens what it counts', async () => {
  await mountApp('/?period=7d')
  await waitFor(() => expect(figures()).not.toContain('—'))
  const [status, stats] = [await world.status(), (await world.callsStats({ period: 'last:7d' } as never)).total]
  expect(items().map((i) => i.querySelector('.summary__label')?.textContent)).toEqual(['此刻 · 在途', '此刻 · 排队', '此刻 · 可用账号', '调用 · 7 天', '用量 · 7 天', '没救回来 · 7 天'])
  expect([figures()[0], figures()[1], figures()[2], figures()[3], figures()[5]]).toEqual([status.in_flight, status.queued, `${status.accounts.callable}/${status.accounts.total}`, stats.calls, stats.segments.not_recovered].map(String))
  expect(items().map((i) => i.classList.contains('is-divided'))).toEqual([false, false, false, true, false, false])
  expect(items().map((i) => i.querySelector('.summary__value > a')?.getAttribute('href'))).toEqual(['/admin/calls?result=running', '/admin/calls?result=running&phase=queued', '/admin/accounts', '/admin/calls', '/admin/calls', '/admin/calls?result=not_recovered'])
})

test('the usage of the window shows its four measures, and a recovered count the failures it was kept from', async () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const token = (value: number) => ({ value, unit: 'token', source: 'measured' as const })
  const usage = { input_tokens: token(1_000), output_tokens: token(20), cache_read_tokens: token(300_000), cache_write_tokens: token(4_000) }
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const answer = await projects(['alpha'])(q)
    return { ...answer, total: { ...answer.total, usage, blocked_failures: 1_234 }, groups: answer.groups?.map((g) => ({ ...g, segments: { ...g.segments, recovered: 3 }, blocked_failures: 7 })) }
  }
  await mountApp('/', { ...bare, callsStats })
  await waitFor(() => expect(figures()).not.toContain('—'))
  const tipOf = async (link: Element | null | undefined): Promise<string> => {
    fireEvent.focus(link as HTMLElement)
    const tip = await waitFor(() => {
      const shown = document.querySelector('[role="tooltip"]')
      expect(shown).not.toBeNull()
      return shown as HTMLElement
    })
    const words = (tip.textContent ?? '').replaceAll('\u00a0', ' ')
    fireEvent.blur(link as HTMLElement)
    await waitFor(() => expect(document.querySelector('[role="tooltip"]')).toBeNull())
    return words
  }
  const used = await tipOf(items()[4].querySelector('.summary__value > a'))
  for (const line of ['输入（未命中缓存）1,000', '缓存读取300,000', '缓存写入4,000', '输出20']) expect(used).toContain(line)
  expect(await tipOf(items()[3].querySelector('.summary__sub a'))).toMatch(/救回的 .* 个调用 · 打开这些调用挡下 1,234 次失败$/)
  expect(await tipOf(main().querySelector('.home-c-absorbed a'))).toMatch(/^alpha .*救回的 3 个调用 · 打开这些调用挡下 7 次失败$/)
})

test.each([
  ['status', [true, true, true, false, false, false]],
  ['callsStats', [false, false, false, true, true, true]],
] as const)('a %s that cannot be read leaves a dash in its own cells, never a zero, and the other cells keep theirs', async (source, dashed) => {
  await mountApp('/', { [source]: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(figures().map((f) => f === '—')).toEqual(dashed))
})

test('past ten projects the rest folds; a project running now is never folded, and the fold says how many of the hidden ones lost calls', async () => {
  const many = Array.from({ length: 14 }, (_, i) => `p-${String(i).padStart(2, '0')}`)
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const answer = await projects(many)(q)
    if (q.dimension !== 'project') return answer
    return { ...answer, groups: answer.groups?.map((g, i) => ({ ...g, calls: 100 - i, segments: { ...g.segments, not_recovered: i === 11 ? 2 : 0 } })) }
  }
  const listed = () => [...main().querySelectorAll('tbody tr .pname')].map((el) => el.textContent)
  await mountApp('/', { ...bare, callsStats, status: running(['p-13']) })
  await waitFor(() => expect(listed()).toEqual([...many.slice(0, 10), 'p-13']))
  fireEvent.click(within(main()).getByRole('button', { name: '展开其余 3 个项目（其中 1 个有没救回来的调用）' }))
  expect(listed()).toEqual(many)
  fireEvent.click(within(main()).getByRole('button', { name: '收起' }))
  expect(listed()).toHaveLength(11)
})

const projects = (names: string[]) => async (q: Record<string, unknown>): Promise<CallsStatsView> => {
  const base = await world.callsStats(q as never)
  if (q.dimension !== 'project') return base
  return { ...base, groups: names.map((key) => ({ ...(base.total as unknown as StatsGroup), key, calls: 4, outcomes: { success: 4 }, buckets: [] })) as StatsGroup[] }
}
/** The configuration names no project, so the table is the statistics and the status alone. */
const bare = { config: async () => ({ ...CONFIG, projects: [] }) }
const running = (names: string[]) => async () => ({ ...(await world.status()), running_projects: names })
const names = (): string[] => [...main().querySelectorAll('tbody tr .pname, tbody tr .home-name')].map((el) => el.textContent ?? '')
const states = (): number => main().querySelectorAll('.pstate').length
/** What the cells of one project's row say, in the order of the columns: name, state, last call, calls… */
const cells = (row: number): (string | null)[] => [...(main().querySelectorAll('tbody tr')[row]?.querySelectorAll('td') ?? [])].slice(0, 4).map((c) => c.textContent)

test('a status that fails is told with its reason and a retry, the table still lists the projects of the statistics with no state word, and the retry fills in the rest', async () => {
  let broken = true
  const status = async () => (broken ? Promise.reject({ code: 'ledger_failed', status: 503 }) : running(['alpha', 'zeta'])())
  await mountApp('/', { ...bare, callsStats: projects(['alpha', 'beta']), status })
  await waitFor(() => expect(main().querySelectorAll('tbody tr')).toHaveLength(2))
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  expect(states()).toBe(0)
  broken = false
  fireEvent.click(within(main()).getByRole('button', { name: '重试' }))
  await waitFor(() => expect(main().querySelectorAll('tbody tr')).toHaveLength(3))
  expect(states()).toBe(3)
  expect(main().textContent).toContain('zeta')
  expect(main().textContent).not.toContain('读取调用账本出错')
})

test('a status still being read leaves the table with the projects of the statistics and no state word, and says nothing is empty', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  await mountApp('/', { ...bare, callsStats: projects(['alpha', 'beta']), status: async () => (await gate, running(['alpha'])()) })
  await waitFor(() => expect(main().querySelectorAll('tbody tr')).toHaveLength(2))
  expect(names().join(' ')).toContain('alpha')
  expect(states()).toBe(0)
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  release()
  await waitFor(() => expect(states()).toBe(2))
  expect(main().textContent).toContain('在跑')
})

test('a project the configuration names has a row with no calls and its state word; one with calls is not listed twice', async () => {
  const config = async () => ({ ...CONFIG, projects: ['alpha', 'quiet-one'].map((name) => ({ ...CONFIG.projects[0], name })) })
  await mountApp('/', { config, callsStats: projects(['alpha']), status: running([]) })
  await waitFor(() => expect([...main().querySelectorAll('tbody tr .pname')].map((el) => el.textContent)).toEqual(['alpha', 'quiet-one']))
  expect(cells(1)).toMatchObject(['quiet-one', '没在跑', '—', '0'])
})

test('a narrow screen keeps the name, the calls and the lost ones, with the state under the name', async () => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 767px)', media: query, addEventListener() {}, removeEventListener() {} }))
  await mountApp('/', { ...bare, callsStats: projects(['alpha', 'beta']), status: running(['alpha']) })
  await waitFor(() => expect(states()).toBe(2))
  expect([...main().querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['项目', '调用', '没救回来'])
  expect([...main().querySelectorAll('tbody tr')].map((tr) => tr.querySelector('td')?.textContent)).toEqual(['alpha在跑', 'beta没在跑'])
})

test('a group made only of refusals is a row with its own counts when the configuration names the project, and no row when it does not', async () => {
  const config = async () => ({ ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'eval' }] })
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const base = await world.callsStats(q as never)
    if (q.dimension !== 'project') return base
    const group = (key: string, calls: number) => ({ ...(base.total as unknown as StatsGroup), key, calls, outcomes: { refused: calls }, buckets: [] }) as StatsGroup
    return { ...base, groups: [group('eval', 4), group('ghost', 3)] }
  }
  await mountApp('/', { config, callsStats, status: running([]) })
  await waitFor(() => expect(main().querySelectorAll('tbody tr')).toHaveLength(1))
  expect(cells(0)).toEqual(['eval', '没在跑', expect.stringMatching(/\d\d:\d\d$/), '4'])
})

test('a configuration still being read keeps the table from saying no project has calls, then lists the project the configuration names', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  const config = async () => (await gate, { ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'quiet-one' }] })
  let answered = false
  const callsStats = async (q: Record<string, unknown>) => {
    const answer = await projects([])(q)
    answered ||= q.dimension === 'project'
    return answer
  }
  await mountApp('/', { config, callsStats, status: running([]) })
  await waitFor(() => expect(figures()[2]).toMatch(/^\d+\/\d+$/))
  await waitFor(() => expect(answered).toBe(true))
  await act(async () => {})
  expect(main().textContent).toContain('正在读取')
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  release()
  await waitFor(() => expect(cells(0)).toEqual(['quiet-one', '没在跑', '—', '0']))
})

test('a window with no ledger keeps its words though the configuration names projects, and lists none of them', async () => {
  const config = async () => ({ ...CONFIG, projects: [{ ...CONFIG.projects[0], name: 'quiet-one' }] })
  const callsStats = async (q: Record<string, unknown>): Promise<CallsStatsView> => {
    const base = await world.callsStats(q as never)
    return { ...base, groups: [], window: { ...base.window, from: base.window.to } }
  }
  await mountApp('/', { config, callsStats, status: running([]) })
  await waitFor(() => expect(main().textContent).toContain('这段时间没有账'))
  await waitFor(() => expect(queries('config')).toHaveLength(1))
  await act(async () => {})
  expect(names()).toEqual([])
})

test('a statistics read that fails still shows the table block as unread, not as empty', async () => {
  await mountApp('/', { callsStats: async (q) => (q.dimension === 'project' ? Promise.reject({ code: 'ledger_failed', status: 503 }) : world.callsStats(q as never)) })
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().querySelector('tbody')).toBeNull()
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
})

test('statistics with no project and a status not read yet say nothing is empty: the head waits for the status and then lists the running project', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  const none = async (q: Record<string, unknown>): Promise<CallsStatsView> => ({ ...(await world.callsStats(q as never)), groups: [] })
  await mountApp('/', { ...bare, callsStats: none, status: async () => (await gate, running(['zeta'])()) })
  await waitFor(() => expect(main().textContent).toContain('正在读取'))
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  release()
  await waitFor(() => expect(names().join(' ')).toContain('zeta'))
  await leaveApp()
  await mountApp('/', { ...bare, callsStats: none, status: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().textContent).not.toContain('这段时间没有项目的调用')
  expect(within(main()).getAllByRole('button', { name: '重试' })).toHaveLength(1)
})

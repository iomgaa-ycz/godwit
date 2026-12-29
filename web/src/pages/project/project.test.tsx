import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import type { AdminApi } from '../../data/api'
import type { Config } from '../../data/contract'
import { recover } from '../../data/poll'
import { CONFIG } from '../../mock/contract/samples'
import { createWorld } from '../../mock/contract/world'
import { entries, leaveApp, main, mountApp, queries, search, settled, where } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const saved: { name: string; text: string }[] = []
beforeEach(() => {
  saved.length = 0
  URL.createObjectURL = () => 'blob:test'
  URL.revokeObjectURL = () => {}
  HTMLAnchorElement.prototype.click = function click(this: HTMLAnchorElement) {
    saved.push({ name: this.download, text: '' })
  }
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => {} } })
})

const token = (value: number, source: 'measured' | 'unavailable' = 'measured') => ({ value, unit: 'token', source })
const projectStats = () => queries('callsStats').filter((q) => q.project !== undefined)

test('a project with no calls and nothing running still has its page, with a head, counts and the empty states', async () => {
  await mountApp('/projects/idle-project')
  await settled()
  expect(main().textContent).toContain('idle-project')
  expect(main().textContent).toContain('没救回来')
  expect(main().textContent).not.toMatch(/没有这个项目|配置里没有|找不到/)
  expect(projectStats()[0]).toMatchObject({ project: 'idle-project' })
})

test('the head has editorial hero metrics, delivery rate, blocked failures, usage flow, and clickable queued/switched counts in the policy strip', async () => {
  const world = createWorld()
  const patch = {
    calls: 1111,
    segments: { first_try: 700, recovered: 222, not_recovered: 189, other: 0, undetermined: 0 },
    outcomes: { success: 922, exhausted: 189 },
    queued_calls: 555,
    switched_calls: 666,
    blocked_failures: 777,
    usage: { input_tokens: token(76_000_000), output_tokens: token(33_090_000), cache_read_tokens: token(446_000_000), cache_write_tokens: token(0) },
  }
  await mountApp('/projects/alpha', { callsStats: async (q) => { const a = await world.callsStats(q); return { ...a, total: { ...a.total, ...patch } } } })
  await settled()
  expect(main().querySelector('.proj-hero')?.textContent).toContain('1,111')
  expect(main().querySelector('.proj-hero')?.textContent).toContain('5.55 亿 token')
  expect(main().querySelector('.proj-kpi__sub')?.textContent).toBe('入 5.22 亿 → 出 3,309 万')
  expect(main().querySelector('.delivery')?.textContent).toContain('700')
  expect(main().querySelector('.delivery')?.textContent).toContain('222')
  expect(main().querySelector('.delivery')?.textContent).toContain('189')
  expect(main().querySelector('.delivery')?.textContent).toContain('挡下 777 次失败')
  const policyCounts = [...main().querySelectorAll('.proj-policy__metric')].map((el) => [el.querySelector('.proj-policy__label')?.textContent, el.querySelector('.proj-policy__num')?.textContent, el.querySelector('a')?.getAttribute('href')])
  expect(policyCounts).toEqual([
    ['排过队', '555', expect.stringContaining('queued=1')],
    ['换过账号', '666', expect.stringContaining('switched=1')],
  ])
  expect(main().textContent).not.toMatch(/(input|output|cache_read|cache_write)_tokens/)
  expect(main().textContent).not.toContain('等过上游')
})

test('a project with no usage and no blocked failures shows a dash and no 挡下 line', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha', { callsStats: async (q) => { const a = await world.callsStats(q); return { ...a, total: { ...a.total, calls: 3, usage: {}, blocked_failures: 0 } } } })
  await settled()
  expect(main().querySelector('.proj-kpi__usage')?.textContent).toBe('—')
  expect(main().textContent).not.toContain('挡下')
})

test('a side nobody reported is named under the total as what is missing from it, and is never a zero', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha', {
    callsStats: async (q) => {
      const a = await world.callsStats(q)
      return { ...a, total: { ...a.total, calls: 3, usage: { input_tokens: token(0, 'unavailable'), output_tokens: token(5_000) } } }
    },
  })
  await settled()
  expect(main().querySelector('.proj-kpi__usage')?.textContent).toBe('5,000 token')
  expect(main().querySelector('.proj-kpi__sub')?.textContent).toBe('至少，上游没报输入')
})

test('a usage whose every measure is unreported shows a dash', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha', {
    callsStats: async (q) => {
      const a = await world.callsStats(q)
      return { ...a, total: { ...a.total, calls: 3, usage: { input_tokens: token(0, 'unavailable') } } }
    },
  })
  await settled()
  expect(main().querySelector('.proj-kpi__usage')?.textContent).toBe('—')
})

test('the calls tab counts each result; 不可判定 stands where there are some or it is chosen', async () => {
  const world = createWorld()
  const counted = async (path: string, undetermined: number) => {
    await mountApp(path, { callsStats: async (q) => { const a = await world.callsStats(q); return { ...a, total: { ...a.total, segments: { first_try: 5, recovered: 0, not_recovered: 0, other: 1, undetermined } } } } })
    await settled()
    const names = [...main().querySelectorAll('.scounts .scount__label')].map((el) => el.textContent)
    await leaveApp()
    return names
  }
  const [before, after] = [['全部', '首次即成功', '救回'], ['没救回来', '其他（含被拒）']]
  expect(await counted('/projects/alpha?tab=calls', 4)).toEqual([...before, '不可判定', ...after])
  expect(await counted('/projects/alpha?tab=calls', 0)).toEqual([...before, ...after])
  expect(await counted('/projects/alpha?tab=calls&result=undetermined', 0)).toEqual([...before, '不可判定', ...after])
})

const withProjects = (projects: Partial<Config['projects'][number]>[], over: Partial<Config> = {}): Partial<AdminApi> => ({
  config: async () => ({ ...CONFIG, projects: projects.map((p) => ({ name: 'alpha', origin: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts: null, ...p })), ...over }),
})
const rules = () => [...main().querySelectorAll('.rule')].map((r) => ({ text: r.querySelector('.rule__text')?.textContent ?? '', code: r.querySelector('.rule__code')?.textContent ?? null, muted: r.classList.contains('rule--default') }))

test('the page has three tabs, and the rules tab stays in the address', async () => {
  await mountApp('/projects/alpha?tab=rules')
  await settled()
  expect(screen.getAllByRole('tab').map((t) => t.textContent)).toEqual(['概况', '调用', '规矩'])
  expect(search().tab).toBe('rules')
  expect(screen.getByRole('tab', { name: '规矩' }).getAttribute('aria-selected')).toBe('true')
})

test('each field the project wrote is a sentence beside its snippet; each it left out is muted with no snippet', async () => {
  const keys = [{ id: 'team-a', projects: ['alpha', 'eval'], byok: false, no_project: null, source: 'static-keys', origin: 'config' as const }, { id: 'lab', projects: ['eval'], byok: false, no_project: null, source: 'static-keys', origin: 'config' as const }]
  await mountApp('/projects/alpha?tab=rules', withProjects([{ accounts: ['glm-main', 'gone-acct'], models: ['glm-5.3'], max_concurrency: 8, queue_limit: 20, queue_wait_s: 30, policy: 'online', deadline: '6h0m0s' }], { keys }))
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(rules()).toEqual([
    { text: '只用这些账号：glm-main、gone-acct', code: 'accounts: [glm-main, gone-acct]', muted: false },
    { text: '只用这些模型：glm-5.3', code: 'models: [glm-5.3]', muted: false },
    { text: '最多同时跑 8 个调用；满了最多排 20 个，每个最多等 30 秒', code: 'max_concurrency: 8\nqueue_limit: 20\nqueue_wait: 30', muted: false },
    { text: '账号都满了就在账号上排队，被拒就交回；都在冷却时最多等多久按调用类型默认，且不超过 5 分钟（online）', code: 'policy: online', muted: false },
    { text: '满 6 小时还没答上就交回', code: 'deadline: 6h', muted: false },
    { text: '可以报这个项目的 key：team-a', code: '# plugins › static-keys › config › keys › team-a\nprojects: [alpha, eval]', muted: false },
  ])
  expect(within(main()).getByRole('link', { name: 'glm-main' }).getAttribute('href')).toContain('/accounts/glm-main')
  await waitFor(() => expect(within(main()).queryByRole('link', { name: 'gone-acct' })).toBeNull())
  expect(within(main()).getByRole('link', { name: 'online' }).getAttribute('href')).toMatch(/section=policies.*#policy-online$/)
  expect(main().querySelector('.rules__foot')?.textContent).toBe('只读，在 config.yaml 的 projects › alpha 下改')
})

test('what else decides a rule stands behind its name, not on the page', async () => {
  await mountApp('/projects/alpha?tab=rules', withProjects([{ accounts: ['glm-main'], policy: 'online', deadline: '6h0m0s' }]))
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(main().textContent).not.toMatch(/X-Godwit|所属插件/)
  const said = [...main().querySelectorAll<HTMLElement>('.rule__name .term')].map((name) => {
    fireEvent.click(name)
    const text = screen.getByRole('dialog').textContent
    fireEvent.click(name)
    return [name.textContent, text]
  })
  expect(said).toEqual([
    ['失败模式', '单个调用可以用请求头 X-Godwit-Policy 另指定'],
    ['截止时间', '单个调用可以用请求头 X-Godwit-Deadline 另指定'],
    ['key', '一个 key 能报哪些项目，写在它所属插件的配置里'],
  ])
})

test('a config snippet goes to the next line word by word, so no name parts at its hyphen; its text is the snippet', async () => {
  await mountApp('/projects/alpha?tab=rules', withProjects([{ models: ['glm-5.3', 'gpt-6.1-sol'], accounts: null }]))
  const code = await waitFor(() => {
    const found = [...main().querySelectorAll('.rule__code')].find((el) => el.textContent?.startsWith('models'))
    expect(found).toBeTruthy()
    return found as HTMLElement
  })
  expect(code.textContent).toBe('models: [glm-5.3, gpt-6.1-sol]')
  expect([...code.querySelectorAll('.rule__word')].map((w) => w.textContent)).toEqual(['models:', '[glm-5.3,', 'gpt-6.1-sol]'])
})

test('a project the configuration does not name gets every default, muted; no key for it is in ink, not muted', async () => {
  await mountApp('/projects/idle-project?tab=rules')
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(rules().map((r) => [r.muted, r.code])).toEqual([[true, null], [true, null], [true, null], [true, null], [true, null], [false, null]])
  expect(rules()[3].text).toBe('没写失败模式，用各模型自己的默认：online、standard')
  expect(rules()[4].text).toBe('没写截止时间，按失败模式的；模式也没写时按调用类型的默认')
  expect(rules()[5].text).toBe('没有 key 可以报这个项目')
  expect(queries('calls')).toEqual([])
})

test('a written 0 is no limit beside its snippet; the mode line says what happens when every account is full and when every one is cooling, a 0 wait not at all', async () => {
  const policies = CONFIG.policies.map((p) => (p.name === 'experiment' ? { ...p, table: { ...p.table, stall: '30m0s', on_full: 'wait' as const } } : p.name === 'online' ? { ...p, table: { ...p.table, round_wait_max: '8s' } } : p))
  await mountApp('/projects/alpha?tab=rules', withProjects([{ max_concurrency: 0, policy: 'experiment', deadline: 'none' }], { policies }))
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(rules()[2]).toEqual({ text: '同时跑几个调用不限', code: 'max_concurrency: 0', muted: false })
  expect(rules()[3].text).toBe('账号都满了就等，30 分钟没进展就放手；都在冷却时最多等 30 分钟，等不到账号恢复就交回（experiment）')
  expect(rules()[4]).toEqual({ text: '不设截止时间', code: 'deadline: none', muted: false })
  await leaveApp()
  await mountApp('/projects/alpha?tab=rules', withProjects([{ policy: 'online' }], { policies }))
  await waitFor(() => expect(rules()[3]?.text).toBe('账号都满了就在账号上排队，被拒就交回；都在冷却时最多等 8 秒，等不到账号恢复就交回（online）'))
  await leaveApp()
  await mountApp('/projects/alpha?tab=rules', withProjects([{ policy: 'online' }], { policies: policies.map((p) => (p.name === 'online' ? { ...p, table: { ...p.table, round_wait_max: '0s' } } : p)) }))
  await waitFor(() => expect(rules()[3]?.text).toBe('账号都满了就在账号上排队，被拒就交回；都在冷却时不等，交回（online）'))
  await leaveApp()
  await mountApp('/projects/alpha?tab=rules', withProjects([{ policy: 'standard' }], { policies }))
  await waitFor(() => expect(rules()[3]?.text).toBe('账号都满了就等，45 秒没进展就放手；都在冷却时最多等 45 秒，等不到账号恢复就交回（standard）；调用 deepseek-v4-pro 会被拒（不许用这个模式）'))
})

test('a mode that waits when full is not held to the queue caps; calls with their own key skip the list and the cap', async () => {
  const policies = CONFIG.policies.map((p) => (p.name === 'experiment' ? { ...p, table: { ...p.table, on_full: 'wait' as const } } : p))
  const keys = [{ id: 'team-a', projects: ['alpha'], byok: true, no_project: null, source: 'static-keys', origin: 'config' as const }]
  await mountApp('/projects/alpha?tab=rules', withProjects([{ policy: 'experiment', max_concurrency: 8, queue_limit: 20, queue_wait_s: 30 }], { policies, keys }))
  await waitFor(() => expect(rules()).toHaveLength(7))
  expect(rules()[2]).toEqual({ text: '最多同时跑 8 个调用；满了就排着等，写的排队人数和时长对 experiment 的调用不起作用', code: 'max_concurrency: 8\nqueue_limit: 20\nqueue_wait: 30', muted: false })
  expect(rules()[3]).toEqual({ text: '自带上游 key 的调用不受账号名单和并发上限约束', code: null, muted: true })
  await leaveApp()
  await mountApp('/projects/alpha?tab=rules', withProjects([{ models: ['glm-5.3', 'deepseek-v4-pro'], max_concurrency: 8, queue_limit: 20, queue_wait_s: 30 }], { policies }))
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(rules()[2]?.text).toBe('最多同时跑 8 个调用；满了最多排 20 个，每个最多等 30 秒；standard 的调用满了就排着等，不受排队人数和时长限制')
  expect(rules()[3]?.text).toBe('没写失败模式，用各模型自己的默认：online、standard')
  expect(within(main()).getAllByRole('link', { name: 'standard' })[0]?.getAttribute('href')).toMatch(/#policy-standard$/)
})

test('the foot of a stored project does not send the reader to config.yaml', async () => {
  await mountApp('/projects/by-name?name=~alice&tab=rules', withProjects([{ name: '~alice', origin: 'store', max_concurrency: 4 }]))
  await waitFor(() => expect(rules()[2]?.text).toBe('最多同时跑 4 个调用；满了排队不限人数，等多久不限'))
  expect(main().querySelector('.rules__foot')?.textContent).toBe('只读，这个项目存在网关里，不在 config.yaml 里')
})

test('a key list that was not read, or not all of it, says so on the keys line', async () => {
  await mountApp('/projects/eval?tab=rules', withProjects([{ name: 'eval', policy: 'experiment' }], { keys: [], keys_listed: false, keys_error: 'failed' }))
  await waitFor(() => expect(rules()[5]).toEqual({ text: '读取 key 名单失败，详情见网关日志', code: null, muted: true }))
  await leaveApp()
  await mountApp('/projects/eval?tab=rules', withProjects([{ name: 'eval', policy: 'experiment' }], { keys_complete: false }))
  await waitFor(() => expect(rules()[5]?.text).toBe('没有 key 可以报这个项目；另有鉴权插件没有给出 key 名单'))
})

test('the rules stand when the summary cannot be read; the ledger tabs say why', async () => {
  await mountApp('/projects/alpha?tab=rules', { callsStats: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(rules()).toHaveLength(6))
  expect(main().querySelector('.summary')).toBeNull()
  await act(() => router.navigate({ to: '.', search: (p: Record<string, unknown>) => ({ ...p, tab: undefined }) } as never))
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
})

test('a window with no ledger keeps its words when a later read fails, under the words of that failure', async () => {
  const world = createWorld()
  let failing = false
  await mountApp('/projects/alpha', { callsStats: async (q) => { if (failing) throw { code: 'ledger_failed', status: 503 }; const a = await world.callsStats(q); return { ...a, window: { ...a.window, to: a.window.from } } } })
  await waitFor(() => expect(main().textContent).toContain('这段时间没有账'))
  failing = true
  await act(() => recover())
  await waitFor(() => expect(main().textContent).toContain('读取调用账本出错'))
  expect(main().textContent).toContain('这段时间没有账')
  expect(screen.getAllByRole('tab')).toHaveLength(3)
})

test('a project name that is not a path segment opens by the name query and keeps its name through the requests', async () => {
  for (const name of ['a/b', '..', '.', '.hidden', 'a.b', 'a%2Fb', '中文', 'By-Name', '~alice', 'x'.repeat(512)]) {
    await mountApp(`/projects/by-name?name=${encodeURIComponent(name)}`)
    await settled()
    expect(router.state.location.pathname).toBe('/projects/by-name')
    expect(search().name).toBe(name)
    expect(projectStats()[0]?.project, name).toBe(name)
    await leaveApp()
  }
})

test('a safe project name opens by its path, and the name none leaves for the calls of no project', async () => {
  await mountApp('/projects/smoke-a')
  await settled()
  expect(projectStats()[0]).toMatchObject({ project: 'smoke-a' })
  await leaveApp()
  await mountApp('/projects/none?period=24h')
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls'))
  expect(search()).toMatchObject({ project: 'none', period: '24h' })
  expect(entries()).toBe(1)
})

test('the name none leaves with the old window key too, so the window of the link is not lost', async () => {
  await mountApp('/projects/none?range=24h')
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls'))
  await settled()
  const asked = queries('calls').find((q) => q.project === 'none')
  expect(asked).toMatchObject({ period: 'last:24h' })
  await leaveApp()
  await mountApp('/projects/by-name?name=none&range=24h')
  await waitFor(() => expect(router.state.location.pathname).toBe('/calls'))
  await settled()
  expect(queries('calls').find((q) => q.project === 'none')).toMatchObject({ period: 'last:24h' })
})

test('the calls tab lists this project\'s calls and its counts link to the calls list', async () => {
  await mountApp('/projects/alpha?tab=calls')
  await settled()
  await waitFor(() => expect(queries('calls').some((q) => q.project === 'alpha')).toBe(true))
  const links = [...main().querySelectorAll('a')].map((a) => a.getAttribute('href') ?? '')
  expect(links.some((h) => h.startsWith('/admin/calls') && h.includes('project=alpha'))).toBe(true)
})

test('exporting reads the summary, the endings and the codes with the same window, then the gateway, and saves one file', async () => {
  await mountApp('/projects/alpha')
  await settled()
  fireEvent.click(await screen.findByRole('button', { name: '导出' }))
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '导出' }))
  await waitFor(() => expect(saved).toHaveLength(1))
  expect(saved[0].name).toMatch(/^godwit-ledger-alpha-\d{4}-\d{2}-\d{2}_\d{4}-\d{2}-\d{2}\.json$/)
  const reads = projectStats().slice(-3)
  expect(reads.map((q) => q.dimension)).toEqual([undefined, 'outcome', 'code'])
  for (const q of reads.slice(1)) expect(q).toMatchObject({ start_time: expect.any(String), end_time: expect.any(String) })
  expect(reads[1].start_time).toBe(reads[2].start_time)
  expect(queries('status').length).toBeGreaterThan(0)
  expect(where()).toContain('/projects/alpha')
})

test('the export dialog says what the file holds, and what it could not read of the gateway; parts that count differently are marked in the file alone', async () => {
  const world = createWorld()
  const uneven: Partial<AdminApi> = {
    callsStats: async (q) => {
      const a = await world.callsStats(q)
      return q.dimension === 'code' ? { ...a, total: { ...a.total, calls: a.total.calls + 1 } } : a
    },
  }
  await mountApp('/projects/alpha', uneven)
  await settled()
  fireEvent.click(await screen.findByRole('button', { name: '导出' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('仅含汇总统计与错误码，不含逐条调用与对话内容')).toBeTruthy()
  fireEvent.click(within(dialog).getByRole('button', { name: '导出' }))
  await waitFor(() => expect(saved).toHaveLength(1))
  await waitFor(() => expect(within(dialog).getByRole('status').textContent).toContain('已保存'))
  expect([...dialog.querySelectorAll('p.muted')].map((p) => p.textContent)).toEqual([])
  expect(dialog.textContent).not.toMatch(/不同时刻|不完全一致|自行检查/)
  await leaveApp()
  await mountApp('/projects/alpha', { ...uneven, status: async () => Promise.reject({ code: 'internal_error', status: 500 }) })
  await settled()
  fireEvent.click(await screen.findByRole('button', { name: '导出' }))
  const again = await screen.findByRole('dialog')
  fireEvent.click(within(again).getByRole('button', { name: '导出' }))
  await waitFor(() => expect(saved).toHaveLength(2))
  await waitFor(() => expect([...again.querySelectorAll('p.muted')].map((p) => p.textContent)).toEqual(['网关版本与进程时刻没有取到']))
})

test('closing the export dialog before it ends saves nothing', async () => {
  await mountApp('/projects/alpha')
  await settled()
  fireEvent.click(await screen.findByRole('button', { name: '导出' }))
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '关闭' }))
  expect(saved).toEqual([])
})

test('leaving the page while an export is still reading saves nothing and copies nothing', async () => {
  const world = createWorld()
  let release: () => void = () => {}
  let armed = false
  const gate = new Promise<void>((r) => (release = r))
  const copied: string[] = []
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t: string) => void copied.push(t) } })
  await mountApp('/projects/alpha', { callsStats: async (q) => (await (armed && q.dimension === 'code' ? gate : Promise.resolve()), world.callsStats(q)) })
  await settled()
  armed = true
  const before = projectStats().length
  fireEvent.click(await screen.findByRole('button', { name: '导出' }))
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '导出' }))
  await waitFor(() => expect(projectStats().slice(before).some((q) => q.dimension === 'code')).toBe(true))
  await act(() => router.navigate({ to: '/accounts' }))
  release()
  await act(() => new Promise((r) => setTimeout(r, 50)))
  expect(saved).toEqual([])
  expect(copied).toEqual([])
})

test('an address with no project name says so and asks for nothing', async () => {
  for (const path of ['/projects/by-name', '/projects/by-name?name=', '/projects/By-Name']) {
    await mountApp(path)
    await settled()
    expect(main().textContent, path).toContain('链接里没有项目名')
    expect(queries('callsStats'), path).toEqual([])
    expect(queries('calls'), path).toEqual([])
    await leaveApp()
  }
})

test('an old result word and a page number of the calls tab read as the list reads them', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha?tab=calls&result=unsaved&page=2', { calls: async (q) => ({ ...(await world.calls({ ...q, segment: undefined, offset: 0 })), total: 250, offset: q.offset ?? 0 }) })
  await settled()
  await waitFor(() => expect(queries('calls').some((q) => q.project === 'alpha' && q.offset === 100)).toBe(true))
  expect(queries('calls').find((q) => q.project === 'alpha' && q.offset === 100)).toMatchObject({ segment: 'not_recovered', limit: 100 })
  expect(main().querySelector('.scounts .is-on')?.textContent).toContain('没救回来')
  await waitFor(() => expect(main().querySelector('.pager__text')?.textContent).toContain('101'))
})

test('a window asked for as range=24h is named the last 24 hours in the tips of the counts, as it is in the request', async () => {
  await mountApp('/projects/alpha?range=24h')
  await settled()
  expect(projectStats()[0]).toMatchObject({ period: 'last:24h' })
  const link = await waitFor(() => {
    const el = [...main().querySelectorAll('a.num-link')].find((a) => a.getAttribute('href')?.includes('queued=1'))
    expect(el).toBeDefined()
    return el as HTMLElement
  })
  fireEvent.focus(link)
  expect((await screen.findAllByText(/过去 24 小时.*排过队/)).length).toBeGreaterThan(0)
})

test('a page of the calls tab beyond the last one says there is no such page and leads back to the first of the same result, with no empty table', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha?tab=calls&result=recovered&page=99', { calls: async (q) => ({ ...(await world.calls(q)), rows: [], total: 250, offset: q.offset ?? 0 }) })
  await settled()
  expect(await screen.findByText('没有这一页')).toBeTruthy()
  expect(main().querySelector('table')).toBeNull()
  expect(main().querySelector('.pager__text')).toBeNull()
  expect(main().textContent).not.toContain('这段时间没有调用')
  const back = within(main()).getByRole('link', { name: '回到第一页' })
  expect(back.getAttribute('href')).not.toContain('page=')
  expect(back.getAttribute('href')).toContain('result=recovered')
  expect(back.getAttribute('href')).toContain('tab=calls')
})

test('a calls tab that really has no calls still says so, and a page inside the range has its table and pager', async () => {
  const world = createWorld()
  await mountApp('/projects/alpha?tab=calls', { calls: async (q) => ({ ...(await world.calls(q)), rows: [], total: 0 }) })
  await settled()
  await waitFor(() => expect(main().textContent).toContain('这段时间没有调用'))
  expect(main().textContent).not.toContain('没有这一页')
  await leaveApp()
  await mountApp('/projects/alpha?tab=calls&page=2', { calls: async (q) => ({ ...(await world.calls({ ...q, offset: 0 })), total: 250, offset: q.offset ?? 0 }) })
  await settled()
  await waitFor(() => expect(main().querySelector('.pager__text')).not.toBeNull())
  expect(main().textContent).not.toContain('没有这一页')
})

test('the same notice in English', async () => {
  const { default: i18n } = await import('i18next')
  await i18n.changeLanguage('en')
  try {
    const world = createWorld()
    await mountApp('/projects/alpha?tab=calls&page=99', { calls: async (q) => ({ ...(await world.calls(q)), rows: [], total: 250, offset: q.offset ?? 0 }) })
    await settled()
    expect(await screen.findByText('There is no such page')).toBeTruthy()
    expect(within(main()).getByRole('link', { name: 'Back to the first page' })).toBeTruthy()
  } finally {
    await i18n.changeLanguage('zh-CN')
  }
})

const runningNow = (names: string[]) => async () => ({ ...(await createWorld().status()), running_projects: names })
const state = (): string | null => main().querySelector('.dhead__state')?.textContent ?? null

test('the head says 在跑 for a project the status lists as running and 没在跑 for one it does not, from the one status read of the shell', async () => {
  await mountApp('/projects/alpha', { status: runningNow(['alpha']) })
  await settled()
  expect(state()).toContain('在跑')
  expect(queries('status')).toHaveLength(1)
  await leaveApp()
  await mountApp('/projects/alpha', { status: runningNow(['beta']) })
  await settled()
  expect(state()).toContain('没在跑')
})

test('a status that cannot be read leaves the head with no state word at all, never a false 没在跑', async () => {
  await mountApp('/projects/alpha', { status: async () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await settled()
  expect(main().querySelector('.dhead__title')?.textContent).toBe('alpha')
  expect(main().querySelector('.dhead__state')).toBeNull()
  expect(main().textContent).not.toMatch(/没在跑|在跑/)
})

test('the project title is a plain Sans title, not the mono face', async () => {
  await mountApp('/projects/alpha')
  await settled()
  expect(main().querySelector('.dhead__title')?.classList.contains('mono')).toBe(false)
  expect(main().querySelector('.dhead__title .mono')).toBeNull()
})

test('the overview asks for the summary, model share, unrecovered reasons, and recent 5 calls of this project; the calls tab asks for the summary, model share and the full list and no reasons', async () => {
  await mountApp('/projects/alpha')
  await settled()
  expect(queries('callsStats').map((q) => [q.project, q.dimension ?? null, q.segment ?? null])).toEqual([
    ['alpha', null, null],
    ['alpha', 'model', null],
    ['alpha', 'code', 'not_recovered'],
    ['alpha', 'key_id', null],
  ])
  expect(queries('calls')).toEqual([
    {
      project: 'alpha',
      start_time: expect.any(String),
      end_time: expect.any(String),
      limit: 5,
      sort_by: 'start',
      order: 'desc',
    },
  ])
  await leaveApp()
  await mountApp('/projects/alpha?tab=calls')
  await settled()
  expect(queries('callsStats').map((q) => [q.project, q.dimension ?? null])).toEqual([
    ['alpha', null],
    ['alpha', 'model'],
  ])
  expect(queries('calls')).toEqual([{ project: 'alpha', period: '7d', limit: 100 }])
  expect(queries('status')).toHaveLength(1)
})

test('the calls tab of the running result reads the running list once and no period', async () => {
  await mountApp('/projects/alpha?tab=calls&result=running')
  await settled()
  expect(queries('calls')).toEqual([{ segment: 'running', project: 'alpha', limit: 100 }])
  expect(queries('callsStats')[0]?.project).toBe('alpha')
})

test('the calls tab shades the rows that were not recovered in a mixed list and none in the list filtered to them', async () => {
  await mountApp('/projects/beta?tab=calls')
  await settled()
  expect(main().querySelectorAll('tbody tr.is-alert').length).toBeGreaterThan(0)
  await leaveApp()
  await mountApp('/projects/beta?tab=calls&result=not_recovered')
  await settled()
  expect(main().querySelectorAll('tbody tr').length).toBeGreaterThan(0)
  expect(main().querySelectorAll('tbody tr.is-alert')).toHaveLength(0)
})

test.each([
  ['', { period: '7d' }],
  ['&range=24h', { period: '7d' }],
  [`&from=${Date.parse('2026-11-01T00:00:00Z')}&to=${Date.parse('2026-11-02T00:00:00Z')}`, { start_time: '2026-11-01T00:00:00.000Z', end_time: '2026-11-02T00:00:00.000Z' }],
])('an address with the whole ledger%s reads its list over the window its summary reads', async (extra, win) => {
  await mountApp(`/projects/alpha?period=all${extra}&tab=calls`)
  await settled()
  const summaryRead = queries('callsStats').find((q) => q.dimension === undefined)
  expect({ project: summaryRead?.project, period: summaryRead?.period, start_time: summaryRead?.start_time, end_time: summaryRead?.end_time }).toEqual({
    project: 'alpha',
    period: undefined,
    start_time: undefined,
    end_time: undefined,
    ...win,
  })
  expect(queries('calls')).toEqual([{ project: 'alpha', ...win, limit: 100 }])
})

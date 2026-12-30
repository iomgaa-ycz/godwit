import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES } from '../../data/contract'
import { createWorld } from '../../mock/contract/world'
import { entries, leaveApp, main, mountApp, queries, search, settled, where, withPricing } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.unstubAllGlobals()
  await leaveApp()
})

const total = (await createWorld().callsStats({ period: '7d' })).total
const tile = (name: RegExp) => within(main()).getByRole('link', { name })
const listCalls = () => queries('calls').filter((q) => q.segment !== 'running')

test('every count of the title is a link that sets the whole result slot', async () => {
  await mountApp('/calls')
  await settled()
  const names = ['全部', '首次即成功', '救回', '不可判定', '没救回来', '被拒', '进行中']
  for (const name of names) expect(tile(new RegExp(`^${name}`))).toBeTruthy()
  expect(tile(/^被拒/).getAttribute('href')).toContain('outcome=refused')
  expect(tile(/^被拒/).getAttribute('href')).not.toContain('result=')
  expect(tile(/^进行中/).getAttribute('href')).toContain('result=running')
  expect(tile(/^全部/).getAttribute('href')).not.toMatch(/result=|outcome=/)
  expect(tile(/^全部/).textContent).toContain(String(total.calls))
})

test('clicking a tile after the refused tile leaves no outcome behind', async () => {
  await mountApp('/calls?outcome=refused&project=alpha')
  await settled()
  fireEvent.click(tile(/^首次即成功/))
  await waitFor(() => expect(search()).toMatchObject({ result: 'first_try', project: 'alpha' }))
  expect(search()).not.toHaveProperty('outcome')
})

test('the refused tile asks for the refused outcome and the title counts stay whole while it is lit', async () => {
  await mountApp('/calls?outcome=refused')
  await settled()
  const refusedList = listCalls().at(-1)
  expect(refusedList).toMatchObject({ outcome: 'refused' })
  expect(refusedList).not.toHaveProperty('segment')
  expect(tile(/^全部/).textContent).toContain(String(total.calls))
  expect(tile(/^被拒/).classList.contains('is-on')).toBe(true)
  expect(tile(/^全部/).classList.contains('is-on')).toBe(false)
})

test('a result filter changes the chart and the list but not the title counts', async () => {
  await mountApp('/calls?result=recovered')
  await settled()
  const stats = queries('callsStats').filter((q) => q.dimension === undefined)
  expect(stats.some((q) => q.segment === 'recovered')).toBe(true)
  expect(stats.some((q) => q.segment === undefined)).toBe(true)
  expect(listCalls().at(-1)).toMatchObject({ segment: 'recovered' })
})

test('an old address is read at once and rewritten once, without a new history entry', async () => {
  await mountApp('/calls?result=unsaved&mode=fast&key=team-a&range=24h')
  await waitFor(() => expect(search()).toMatchObject({ result: 'not_recovered', policy: 'fast', key_id: 'team-a', period: '24h' }))
  expect(entries()).toBe(1)
  expect(search()).not.toHaveProperty('mode')
  expect(search()).not.toHaveProperty('key')
  for (const q of queries('calls')) expect(q).not.toHaveProperty('mode')
  expect(listCalls()[0]).toMatchObject({ segment: 'not_recovered', policy: 'fast', key_id: 'team-a', period: 'last:24h' })
})

test('an address the gateway would refuse sends nothing and keeps its keys as written after the rewrite', async () => {
  await mountApp('/calls?call_id=1e3&mode=x')
  await waitFor(() => expect(search()).toMatchObject({ call_id: '1e3', policy: 'x' }))
  expect(await screen.findByText('调用 ID 只含数字')).toBeTruthy()
  expect(queries('calls')).toEqual([])
  expect(queries('callsStats')).toEqual([])
  expect(entries()).toBe(1)
})

test('a 32-digit call id stays text from arrival to the request, on the second page too', async () => {
  const id = '12345678901234567890123456789012'
  await mountApp(`/calls?call_id=${id}&page=2`)
  await settled()
  expect(listCalls()[0]).toMatchObject({ call_id: id, offset: 100 })
  expect(search()).toMatchObject({ call_id: id, page: 2 })
  expect(where()).toContain(`call_id=${id}`)
})

test('a hand-made window is asked for as two instants and not replaced by the default week', async () => {
  const to = Date.UTC(2026, 11, 16, 6)
  const from = to - 3_600_000
  await mountApp(`/calls?from=${from}&to=${to}`)
  await settled()
  expect(listCalls()[0]).toMatchObject({ start_time: new Date(from).toISOString(), end_time: new Date(to).toISOString() })
  expect(listCalls()[0]).not.toHaveProperty('period')
})

test('running calls are asked for without a window, however the window was written', async () => {
  const to = Date.UTC(2026, 11, 16, 6)
  for (const path of ['/calls?result=running', '/calls?result=running&period=24h', `/calls?result=running&from=${to - 1000}&to=${to}`]) {
    await mountApp(path)
    await settled()
    const list = queries('calls').find((q) => q.segment === 'running' && q.limit === 100)
    expect(list, path).toBeDefined()
    for (const key of ['period', 'start_time', 'end_time']) expect(list, `${path} ${key}`).not.toHaveProperty(key)
    await leaveApp()
  }
})

test('a running call shows how long it has run so far, and a finished one how long it took', async () => {
  await mountApp('/calls?result=running')
  await settled()
  const durations = () => [...main().querySelectorAll('tbody tr')].map((tr) => tr.children[5]?.textContent ?? '')
  expect(durations().length).toBeGreaterThan(0)
  for (const d of durations()) expect(d).toMatch(/^已 \d.*(秒|分|小时)$/)
  await leaveApp()
  await mountApp('/calls')
  await settled()
  expect(durations().length).toBeGreaterThan(0)
  for (const d of durations()) expect(d).toMatch(/^\d.*(秒|分|小时)$/)
})

const onScreen = (width: number) => vi.stubGlobal('matchMedia', (query: string) => ({ matches: width <= Number(query.match(/max-width: (\d+)px/)?.[1]), media: query, addEventListener() {}, removeEventListener() {} }))

test('a smaller screen leaves nothing out: a medium one has the project under the model and the process under the outcome; a narrow one says when, how it ended, the model, the project, what the gateway did, then the usage, its units set close, over the duration', async () => {
  const read = async () => {
    await mountApp('/calls')
    await settled()
    const said = { heads: [...main().querySelectorAll('thead th')].map((th) => th.textContent), rows: [...main().querySelectorAll('tbody tr')].map((tr) => [...tr.children].map((td) => td.textContent ?? '')) }
    await leaveApp()
    return said
  }
  const wide = await read()
  onScreen(900)
  const medium = await read()
  onScreen(400)
  const narrow = await read()
  expect(wide.rows.length).toBeGreaterThan(0)
  expect(narrow.heads).toEqual([wide.heads[0], wide.heads[6]])
  const orNothing = (cell: string) => (cell === '—' ? '' : cell)
  expect(medium.heads).toEqual(['时间', '模型 · 项目', '结局 · 过程', '时长', '用量 · 入 → 出'])
  expect(medium.rows).toEqual(wide.rows.map(([time, project, model, outcome, process, duration, usage]) => [time, `${model}${project}`, `${outcome}${orNothing(process)}`, duration, usage]))
  expect(narrow.rows).toEqual(wide.rows.map(([time, project, model, outcome, process, duration, usage]) => [`${time}${outcome}${orNothing(model)}${project}${orNothing(process)}`, `${usage.replace(/ (?=[万亿])/g, '')}${duration}`]))
  expect(new Set(wide.rows.map((r) => orNothing(r[4]))).size).toBeGreaterThan(2)
})

test.each([1440, 900, 400])('a press on what the gateway did for a call opens its figures and stays on the list, the row around it opens the call (screen of %i)', async (width) => {
  onScreen(width)
  await mountApp('/calls')
  await settled()
  const tags = main().querySelector<HTMLButtonElement>('tbody .proc')
  if (!tags) throw new Error('no tags')
  expect(tags.closest('a')).toBeNull()
  fireEvent.click(tags)
  expect(screen.getByRole('dialog').textContent).toContain('尝试')
  expect(where()).toBe('/admin/calls')
  fireEvent.click(tags.closest('tr')?.querySelector('a') as HTMLElement)
  await waitFor(() => expect(where()).toMatch(/^\/admin\/calls\/.+/))
  await settled()
})

test('the sort button says the sort the list really has, and a running list falls back to the start for sorts it lacks', async () => {
  const cases: [string, string, string | undefined][] = [
    ['/calls?result=running&sort=duration', '按时长', 'duration'],
    ['/calls?result=running&sort_by=attempts', '按尝试次数', 'attempts'],
    ['/calls?result=running&sort_by=project', '按项目', 'project'],
    ['/calls?result=running&sort_by=model', '按模型', 'model'],
    ['/calls?result=running&sort_by=end', '按开始时刻', undefined],
    ['/calls?result=running&sort_by=status', '按开始时刻', undefined],
    ['/calls?result=running', '按开始时刻', undefined],
    ['/calls?sort_by=status', '按状态', 'status'],
  ]
  for (const [path, label, by] of cases) {
    await mountApp(path)
    await settled()
    expect(main().querySelector('.calls-sort__value')?.textContent, path).toBe(label)
    const list = path.includes('running') ? queries('calls').find((q) => q.segment === 'running' && q.limit === 100) : listCalls()[0]
    expect(list?.sort_by, path).toBe(by)
    await leaveApp()
  }
})

test('a finished list offers seven sorts and a running list five', async () => {
  await mountApp('/calls')
  await settled()
  fireEvent.pointerDown(main().querySelector('.calls-sort') as HTMLElement, { button: 0, ctrlKey: false, pointerType: 'mouse' })
  expect((await screen.findAllByRole('menuitem')).map((i) => i.textContent)).toEqual(['按开始时刻', '按结束时刻', '按时长', '按尝试次数', '按状态', '按项目', '按模型'])
  await leaveApp()
  await mountApp('/calls?result=running')
  await settled()
  fireEvent.pointerDown(main().querySelector('.calls-sort') as HTMLElement, { button: 0, ctrlKey: false, pointerType: 'mouse' })
  expect((await screen.findAllByRole('menuitem')).map((i) => i.textContent)).toEqual(['按开始时刻', '按时长', '按尝试次数', '按项目', '按模型'])
})

test('the project filter offers the projects the configuration names, the one in the address and the calls without one', async () => {
  await mountApp('/calls?project=old-eval')
  await settled()
  fireEvent.pointerDown(within(main()).getByRole('button', { name: /^项目/ }), { button: 0, ctrlKey: false, pointerType: 'mouse' })
  await waitFor(() => expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['全部', 'alpha', 'eval', 'old-eval', '未报项目']))
  expect(queries('config')).toHaveLength(1)
})

test('the running tile keeps no result of the ended calls and no window of the finished ones', async () => {
  await mountApp('/calls?result=recovered&outcome=success&code=x&period=24h')
  await settled()
  fireEvent.click(tile(/^进行中/))
  await waitFor(() => expect(search()).toMatchObject({ result: 'running' }))
  for (const key of ['outcome', 'code']) expect(search()).not.toHaveProperty(key)
})

test('a call row opens its call by the id and the whole process start, and the detail asks for exactly that', async () => {
  await mountApp('/calls?call_id=100007&period=7d')
  await settled()
  const link = await waitFor(() => {
    const found = [...main().querySelectorAll('a')].find((a) => /\/admin\/calls\/100007\?process=/.test(a.getAttribute('href') ?? ''))
    if (!found) throw new Error('no row link yet')
    return found
  })
  const process = decodeURIComponent((link.getAttribute('href') ?? '').split('process=')[1] ?? '')
  expect(process).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{9}Z$/)
  fireEvent.click(link)
  await waitFor(() => expect(queries('call')).toHaveLength(1))
  expect(queries('call')[0]).toBe(`100007@${process}`)
})

test('no title count is lit while the list follows a mix the counts cannot show', async () => {
  await mountApp('/calls?result=first_try&outcome=refused')
  await settled()
  const lit = [...main().querySelectorAll('.scounts .scount.is-on')]
  expect(lit).toEqual([])
})

test('the reasons are those of the calls that were not recovered: the view lights that count for the chart and the table, and any other count leaves the view', async () => {
  await mountApp('/calls?project=alpha')
  await settled()
  fireEvent.click(screen.getByRole('radio', { name: '按原因归组' }))
  await waitFor(() => expect(search()).toMatchObject({ result: 'not_recovered', project: 'alpha' }))
  expect(search()).toHaveProperty('group')
  await settled()
  expect(tile(/^没救回来/).classList.contains('is-on')).toBe(true)
  expect(tile(/^全部/).classList.contains('is-on')).toBe(false)
  expect(queries('callsStats').filter((q) => q.dimension === undefined).at(-1)).toMatchObject({ segment: 'not_recovered', project: 'alpha' })
  expect(tile(/^没救回来/).getAttribute('href')).toContain('group=1')
  fireEvent.click(tile(/^救回/))
  await waitFor(() => expect(search()).toMatchObject({ result: 'recovered', project: 'alpha' }))
  expect(search()).not.toHaveProperty('group')
})

test('an old address of the grouped view, which names no result, lights the count its table holds', async () => {
  await mountApp('/calls?group=1')
  await settled()
  expect([...main().querySelectorAll('.scounts .is-on')].map((el) => el.querySelector('.scount__label')?.textContent)).toEqual(['没救回来'])
})

test('a chosen span is named with both of its days in the period filter', async () => {
  const at = (day: number, hour: number) => new Date(2026, 11, day, hour).getTime()
  await mountApp(`/calls?from=${at(12, 8)}&to=${at(13, 8)}`)
  await settled()
  expect(main().querySelector('.fbar')?.textContent).toContain('12/12 周六 08:00 – 12/13 周日 08:00')
})

test('the page links keep the filters of the list', async () => {
  const world = createWorld()
  await mountApp('/calls?project=alpha&model=glm-5.3', { calls: async (q) => ({ ...(await world.calls(q)), total: 250 }) })
  await settled()
  const next = within(main()).getByRole('link', { name: '下一页' })
  expect(next.getAttribute('href')).toMatch(/project=alpha/)
  expect(next.getAttribute('href')).toMatch(/model=glm-5.3/)
  expect(next.getAttribute('href')).toMatch(/page=2/)
})

test('a window that covers no time says there is no ledger for it', async () => {
  const world = createWorld()
  await mountApp('/calls', { calls: async (q) => { const a = await world.calls(q); return { ...a, rows: [], total: 0, window: { ...a.window, from: a.window.to } } } })
  await settled()
  expect(main().textContent).toContain('这段时间没有账')
})

test('a list with no rows names the condition that leaves it empty, and says there is nothing when there is no condition', async () => {
  const world = createWorld()
  const nothing = { calls: async (q: Parameters<typeof world.calls>[0]) => ({ ...(await world.calls(q)), rows: [], total: 0 }) }
  const says = async (address: string) => {
    await mountApp(address, nothing)
    await settled()
    const said = main().querySelector('tbody')?.textContent ?? main().querySelector('.empty-line')?.textContent
    await leaveApp()
    return said
  }
  expect(await says('/calls')).toBe('这段时间没有调用')
  expect(await says('/calls?project=alpha')).toBe('没有符合这些筛选的调用')
  expect(await says('/calls?result=recovered')).toBe('没有符合这些筛选的调用')
  expect(await says('/calls?result=recovered&outcome=exhausted')).toBe('没有同时满足这两项的调用')
  expect(await says('/calls?result=running')).toBe('此刻没有进行中的调用')
  expect(await says('/calls?result=running&project=alpha')).toBe('没有符合这些筛选的调用')
  expect(await says('/calls?result=running&code=project_required')).toBe('进行中的调用还没有这个条件')
})

test('a link of a reason group sets that code and drops the "no code" flag the address carried', async () => {
  const world = createWorld()
  await mountApp('/calls?result=not_recovered&group=1&code_missing=1', {
    callsStats: async (q) => {
      const base = await world.callsStats(q)
      if (q.dimension !== 'code') return base
      const sample = base.groups?.[0] ?? { ...base.total, key: null, buckets: [] }
      return { ...base, groups: [{ ...sample, key: 'retry_exhausted', calls: 5 }, { ...sample, key: null, calls: 2 }] }
    },
  })
  await settled()
  const rows = await waitFor(() => {
    const found = [...main().querySelectorAll('a.lgroup')]
    expect(found).toHaveLength(2)
    return found
  })
  const keyed = rows.find((a) => a.textContent?.includes('重试到上限')) as HTMLElement
  expect(keyed.getAttribute('href')).toContain('code=retry_exhausted')
  expect(keyed.getAttribute('href')).not.toContain('code_missing')
  const none = rows.find((a) => a.textContent?.includes('没有记录原因')) as HTMLElement
  expect(none.getAttribute('href')).toContain('code_missing=1')
  expect(none.getAttribute('href')).not.toContain('code=')
})

test('a running count that could not be read is a dash on its tile, not a zero', async () => {
  const world = createWorld()
  await mountApp('/calls', { callsStats: async (q) => ((q as Record<string, unknown>).segment === 'running' ? Promise.reject({ code: 'bad_request', status: 400 }) : world.callsStats(q)), calls: async (q) => (q.segment === 'running' ? Promise.reject({ code: 'bad_request', status: 400 }) : world.calls(q)) })
  await settled()
  await waitFor(() => expect(tile(/^进行中/).textContent).toMatch(/—/))
  expect(tile(/^进行中/).textContent).not.toMatch(/0/)
})

test('while the counts are read, and when they cannot be, the strip keeps its place: dashes that still filter, and the running count from its own read', async () => {
  const fail: ((error: unknown) => void)[] = []
  await mountApp('/calls', { callsStats: () => new Promise((_, no) => fail.push(no)) })
  const strip = () => within(main()).getByRole('group', { name: '结局' })
  const dashes = () => ['全部', '首次即成功', '救回', '没救回来', '被拒'].every((name) => tile(new RegExp(`^${name}`)).textContent?.endsWith('—'))
  await waitFor(() => expect(tile(/^进行中/).textContent).toMatch(/\d$/))
  expect(strip().getAttribute('aria-busy')).toBe('true')
  expect(dashes()).toBe(true)
  expect(strip().textContent, 'what may have no calls at all waits for its count').not.toMatch(/不可判定|其他结局/)
  await act(async () => fail.forEach((no) => no({ code: 'ledger_failed', status: 503 })))
  await waitFor(() => expect(main().querySelector('.page-head')?.textContent).toContain('读取调用账本出错'))
  expect(strip().hasAttribute('aria-busy')).toBe(false)
  expect(dashes()).toBe(true)
  expect(tile(/^没救回来/).getAttribute('href')).toContain('result=not_recovered')
})

const alertRows = () => main().querySelectorAll('tbody tr.is-alert').length

test('a list that is already filtered to the calls that were not recovered or to internal errors shades none of its rows, and a mixed list still shades them', async () => {
  await mountApp('/calls')
  await settled()
  expect(alertRows()).toBeGreaterThan(0)
  await leaveApp()
  const world = createWorld()
  const broken = async () => {
    const a = await world.calls({ period: '7d', limit: 100 })
    return { ...a, rows: a.rows.slice(0, 3).map((r) => ({ ...r, outcome: 'internal_error' as const, segment: 'other' as const })), total: 3 }
  }
  for (const [path, over] of [['/calls?result=not_recovered', {}], ['/calls?outcome=internal_error', { calls: broken }]] as const) {
    await mountApp(path, over)
    await settled()
    expect(main().querySelectorAll('tbody tr:not(.is-empty)').length, path).toBeGreaterThan(0)
    expect(alertRows(), path).toBe(0)
    await leaveApp()
  }
})

test('when unfiltered calls include refused rows, the chart fetches refused buckets with an explicit window (no period) and subtracts them from other', async () => {
  await mountApp('/calls')
  await settled()
  const refStats = queries('callsStats').filter((q) => q.outcome === 'refused')
  expect(refStats.length).toBeGreaterThan(0)
  for (const q of refStats) {
    expect(q).not.toHaveProperty('period')
    expect(q).toHaveProperty('start_time')
    expect(q).toHaveProperty('end_time')
  }
  await waitFor(() => expect(main().textContent).toContain('不含被拒调用'))
})

test.each(['exhausted', 'stalled', 'deadline_exceeded'] as const)('a list filtered to the %s outcome, which counts as not recovered, shades none of its rows', async (outcome) => {
  const world = createWorld()
  const rows = async () => {
    const a = await world.calls({ period: '7d', limit: 100 })
    return { ...a, rows: a.rows.slice(0, 3).map((r) => ({ ...r, outcome, segment: 'not_recovered' as const })), total: 3 }
  }
  await mountApp(`/calls?outcome=${outcome}`, { calls: rows })
  await settled()
  expect(main().querySelectorAll('tbody tr:not(.is-empty)').length).toBeGreaterThan(0)
  expect(alertRows()).toBe(0)
})

test('the pricing filters of an address are chips that can be taken off, and the spend sorts are offered only while pricing is on', async () => {
  const sorts = async () => {
    fireEvent.pointerDown(main().querySelector('.calls-sort') as HTMLElement, { button: 0, ctrlKey: false, pointerType: 'mouse' })
    return (await screen.findAllByRole('menuitem')).map((i) => i.textContent)
  }
  await mountApp('/calls')
  await settled()
  expect(main().querySelectorAll('.fchip')).toHaveLength(0)
  expect(await sorts()).toHaveLength(7)
  await leaveApp()
  await mountApp('/calls?pricing_status=unpriced&cost_missing=1&list_unpriced=1&sort_by=cost', {}, withPricing(SINGLE_ADMIN_CAPABILITIES))
  await settled()
  expect(listCalls().at(-1)).toMatchObject({ pricing_status: 'unpriced', cost_missing: true, list_unpriced: true, sort_by: 'cost' })
  expect([...main().querySelectorAll('.fchip')].map((c) => c.textContent)).toEqual(['计价没有价格', '花费记录没有可用记录', '参考价没有价格'])
  expect(await sorts()).toEqual(expect.arrayContaining(['按花费', '按参考花费']))
  fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'Escape' })
  fireEvent.click(main().querySelector('.fchip__x') as HTMLElement)
  await waitFor(() => expect(search()).not.toHaveProperty('pricing_status'))
})

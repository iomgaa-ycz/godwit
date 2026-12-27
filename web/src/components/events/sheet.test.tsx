import { setLang } from '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { router } from '../../app/router'
import type { AdminApi } from '../../data/api'
import type { EventDetail, EventImpactGroup, EventTotals, PoolEvent } from '../../data/contract'
import { EVENT_IDS, eventDetail } from '../../mock/contract/events'
import { createWorld, worldNow } from '../../mock/contract/world'
import { entries, fetched, leaveApp, main, mountApp, mountOverHttp, queries, search, settled, where } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const sheet = (): HTMLElement | null => document.querySelector<HTMLElement>('.evsheet')
const tick = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const press = (el: Element) => {
  fireEvent.pointerDown(el, { button: 0, pointerType: 'mouse' })
  fireEvent.mouseDown(el)
  fireEvent.pointerUp(el, { button: 0, pointerType: 'mouse' })
  fireEvent.mouseUp(el)
  fireEvent.click(el)
}
const opened = async (): Promise<HTMLElement> => {
  await waitFor(() => expect(sheet()).not.toBeNull())
  await tick()
  return sheet() as HTMLElement
}
const hrefOf = (el: Element): URL => new URL(el.getAttribute('href') as string, 'http://x')
const rowOf = (id: string): HTMLElement => [...main().querySelectorAll<HTMLElement>('tbody tr')].find((r) => r.querySelector('td.table__primary .mono')?.textContent === id) as HTMLElement

test('the panel of a relayed, finished event over HTTP: each account\'s span, the impact table with its links and totals, and the two calls links; the answer is marked partial and the panel opens on the event all the same', async () => {
  await mountOverHttp(`/accounts?ev=${EVENT_IDS.relay}`)
  const panel = await opened()
  await waitFor(() => expect(panel.querySelector('.evimpact')).not.toBeNull())
  expect((await world.event(EVENT_IDS.relay)).partial).toBe(true)
  expect([...panel.querySelectorAll('.evsheet__note')]).toEqual([])
  expect(fetched.filter((u) => u.startsWith('/admin/v1/events/'))).toEqual([`/admin/v1/events/${EVENT_IDS.relay}`])
  expect(panel.getAttribute('role')).toBe('dialog')
  expect(within(panel).getByRole('heading', { name: /deepseek-v4-pro/ })).toBeTruthy()
  const path = [...panel.querySelectorAll('.evpath li')].map((li) => li.textContent ?? '')
  expect(path.filter((t) => t.includes('熔断'))).toHaveLength(2)
  expect(path.join(' ')).toContain('deepseek-b')
  expect(path.join(' ')).toContain('ds-mixed')
  const head = [...panel.querySelectorAll('thead th')].map((th) => th.textContent)
  expect(head).toEqual(['项目', '怎么样了', '失败模式', '调用'])
  const lines = [...panel.querySelectorAll('tbody tr')].map((tr) => tr.textContent ?? '')
  expect(lines).toHaveLength(3)
  expect(lines.find((l) => l.includes('alpha'))).toContain('出错后救回')
  expect(lines.find((l) => l.includes('beta'))).toContain('等到上游回来')
  expect(lines.find((l) => l.includes('没救回来'))).toContain('重试到上限')
  for (const a of panel.querySelectorAll('tbody a')) {
    const q = hrefOf(a).searchParams
    expect(q.get('event')).toBe(EVENT_IDS.relay)
    expect(q.get('period')).toBe('all')
  }
  expect(panel.querySelector('tfoot')?.textContent).toContain('出错后救回 1 · 等到上游回来 1 · 没救回来 1 · 受影响 3')
  expect([...panel.querySelectorAll('tfoot .phrases--end > .phrases__part')].map((s) => [s.childNodes[0]?.textContent, s.querySelector(':scope > .phrases__dot') !== null])).toEqual([['出错后救回 1', true], ['等到上游回来 1', true], ['没救回来 1', true], ['受影响 3', false]])
  expect(panel.querySelector('tfoot td')?.getAttribute('colspan')).toBe('3')
  expect(panel.querySelectorAll('thead th')).toHaveLength(4)
  expect(panel.querySelector('.evsheet__body .evt__head .evt__dot + .evt__name, .sheet__titles .evt__head .evt__dot + .evt__name')).not.toBeNull()
  const foot = [...panel.querySelectorAll('footer a')].map((a) => a.textContent)
  expect(foot).toEqual(['看这件事涉及的已结束调用（3）'])
  expect(hrefOf(panel.querySelector('footer a') as Element).search).toBe(`?event=${EVENT_IDS.relay}&period=all`)
})

const totals = (over: Partial<EventTotals>): EventTotals => ({ absorbed: 0, waited: 0, unsaved: 0, other: 0, moved: 0, still_waiting: 0, affected_calls: 0, ...over })
const group = (g: Partial<EventImpactGroup> & Pick<EventImpactGroup, 'impact' | 'calls'>): EventImpactGroup => ({
  project: 'alpha', code: null, policy: 'standard', filter: { event: EVENT_IDS.rate, event_impact: g.impact, project: g.project ?? 'alpha', policy: g.policy ?? 'standard' }, ...g,
})
const made = async (impacts: EventImpactGroup[], t: Partial<EventTotals>, over: Partial<PoolEvent> = {}): Promise<EventDetail> => {
  const base = eventDetail(EVENT_IDS.rate)
  return { ...base, partial: false, event: { ...base.event, ...over }, impacts, totals: totals(t) }
}

test('a hand-made detail: the calls of a group are links by the mapping, a reason without words is folded into one line with no link, and a missing reason is worded', async () => {
  const detail = await made(
    [
      group({ impact: 'absorbed', calls: 2, filter: { event: EVENT_IDS.rate, event_impact: 'absorbed', project: 'alpha', policy: 'standard', period: 'all' } }),
      group({ impact: 'moved', calls: 4, filter: { event: EVENT_IDS.rate, event_impact: 'moved', project: 'alpha', policy: 'standard', segment: 'running' } }),
      group({ impact: 'unsaved', calls: 1, code: 'retry_exhausted', filter: { event: EVENT_IDS.rate, event_impact: 'unsaved', project: 'alpha', policy: 'standard', code: 'retry_exhausted', period: 'all' } }),
      group({ impact: 'unsaved', calls: 2, code: 'odd_one', filter: { event: EVENT_IDS.rate, event_impact: 'unsaved', project: 'alpha', policy: 'standard', code: 'odd_one', period: 'all' } }),
      group({ impact: 'unsaved', calls: 3, code: 'odd_two', filter: { event: EVENT_IDS.rate, event_impact: 'unsaved', project: 'alpha', policy: 'standard', code: 'odd_two', period: 'all' } }),
      group({ impact: 'unsaved', calls: 5, code: null, filter: { event: EVENT_IDS.rate, event_impact: 'unsaved', project: 'alpha', policy: 'standard', code_missing: 'true', period: 'all' } }),
    ],
    { absorbed: 2, moved: 4, unsaved: 11, affected_calls: 17 },
  )
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: async () => detail })
  const panel = await opened()
  await waitFor(() => expect(panel.querySelectorAll('tbody tr').length).toBeGreaterThan(0))
  const lines = [...panel.querySelectorAll<HTMLElement>('tbody tr')]
  expect(lines).toHaveLength(5)
  const linkOf = (needle: string): URL | null => {
    const a = lines.find((l) => l.textContent?.includes(needle))?.querySelector('a')
    return a ? hrefOf(a) : null
  }
  expect(linkOf('出错后救回')?.searchParams.get('period')).toBe('all')
  const moved = linkOf('转到别的账号') as URL
  expect(moved.searchParams.get('result')).toBe('running')
  for (const key of ['period', 'from', 'to']) expect(moved.searchParams.has(key)).toBe(false)
  expect(linkOf('重试到上限')?.searchParams.get('code')).toBe('retry_exhausted')
  expect(linkOf('没有记录原因')?.searchParams.get('code_missing')).toBe('1')
  const folded = lines.find((l) => l.textContent?.includes('其他原因')) as HTMLElement
  expect(folded.textContent).toContain('5')
  expect(folded.querySelector('a')).toBeNull()
  const foot = [...panel.querySelectorAll<HTMLAnchorElement>('footer a')]
  expect(foot.map((a) => a.textContent)).toEqual(['看这件事涉及的已结束调用（13）', '看还在进行的（4）'])
  expect(hrefOf(foot[1] as Element).search).toBe(`?event=${EVENT_IDS.rate}&result=running`)
})

test('the impact table keeps groups apart whatever their names hold, and lists the calls that named no project last', async () => {
  const detail = await made(
    [
      group({ project: 'none', impact: 'absorbed', calls: 1 }),
      group({ project: 'a|b', policy: 'c', impact: 'absorbed', calls: 2 }),
      group({ project: 'a', policy: 'b|c', impact: 'absorbed', calls: 3 }),
      group({ project: 'zeta', impact: 'waited', calls: 4 }),
    ],
    { absorbed: 6, waited: 4, affected_calls: 10 },
    { policies: ['b|c', 'c', 'standard'] },
  )
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: async () => detail })
  const panel = await opened()
  await waitFor(() => expect(panel.querySelectorAll('tbody tr').length).toBeGreaterThan(0))
  const cells = [...panel.querySelectorAll('tbody tr')].map((tr) => [...tr.querySelectorAll('td')].map((td) => td.textContent))
  expect(cells.map((c) => [c[0], c[2], c[3]])).toEqual([['a', 'b|c', '3'], ['a|b', 'c', '2'], ['zeta', 'standard', '4'], ['未报项目', 'standard', '1']])
})

test('with one failure policy the impact table has three columns and its total cell spans the two after the label', async () => {
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`)
  const panel = await opened()
  await waitFor(() => expect(panel.querySelector('.evimpact')).not.toBeNull())
  expect(panel.querySelectorAll('thead th')).toHaveLength(3)
  expect(panel.querySelectorAll('tfoot th')).toHaveLength(1)
  expect(panel.querySelector('tfoot td')?.getAttribute('colspan')).toBe('2')
})

test('an event that began today and goes on says so under its title; in English today is written small, as inside any sentence', async () => {
  const detail = await made([], {}, { started_at: new Date(worldNow).toISOString(), ended_at: null })
  const said = async (): Promise<string | null | undefined> => {
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: async () => detail })
    const panel = await opened()
    await waitFor(() => expect(panel.querySelector('.sheet__sub .when')).not.toBeNull())
    const text = panel.querySelector('.sheet__sub')?.textContent
    await leaveApp()
    return text
  }
  expect(await said()).toMatch(/^今天 \d\d:\d\d 起 · /)
  setLang('en')
  try {
    expect(await said()).toMatch(/^since today \d\d:\d\d · /)
  } finally {
    setLang('zh-CN')
  }
})

test('a going event is read again every ten seconds and a finished one is not', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`)
    await opened()
    await waitFor(() => expect(queries('event')).toHaveLength(1))
    await act(async () => void (await vi.advanceTimersByTimeAsync(30_500)))
    expect(queries('event')).toHaveLength(4)
    await leaveApp()
    await mountApp(`/accounts?ev=${EVENT_IDS.relay}`)
    await opened()
    await act(async () => void (await vi.advanceTimersByTimeAsync(30_500)))
    expect(queries('event')).toHaveLength(1)
  } finally {
    vi.useRealTimers()
  }
})

test('an event read as going on and then gone is said, loses its old title and is not read again', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    let gone = false
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, {
      event: async (id: string) => {
        if (gone) throw { code: 'event_not_found', status: 404 }
        return world.event(id)
      },
    })
    const panel = await opened()
    await waitFor(() => expect(panel.textContent).toContain('被限流'))
    gone = true
    await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
    await waitFor(() => expect(sheet()?.textContent).toContain('该事件已不存在，回列表重查'))
    expect(sheet()?.querySelector('.sheet__head')?.textContent).not.toContain('被限流')
    const seen = queries('event').length
    await act(async () => void (await vi.advanceTimersByTimeAsync(40_000)))
    expect(queries('event')).toHaveLength(seen)
  } finally {
    vi.useRealTimers()
  }
})

test('a going event whose next read fails keeps its path and impact table, under the words of that failure and a retry that reads again', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    let ledger = true
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: async (id: string) => (ledger ? world.event(id) : Promise.reject({ code: 'ledger_failed', status: 503 })) })
    const panel = await opened()
    await waitFor(() => expect(panel.querySelector('.evpath')).not.toBeNull())
    const shown = [panel.querySelectorAll('.evpath li').length, panel.querySelectorAll('tbody tr').length]
    expect(shown.every((n) => n > 0)).toBe(true)
    ledger = false
    await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
    await waitFor(() => expect(sheet()?.textContent).toContain('读取调用账本出错，详情见网关日志'))
    const body = sheet()?.querySelector('.evsheet__body') as HTMLElement
    expect(body.firstElementChild?.classList.contains('empty-line')).toBe(true)
    expect([body.querySelectorAll('.evpath li').length, body.querySelectorAll('tbody tr').length]).toEqual(shown)
    expect(sheet()?.querySelector('.sheet__head')?.textContent).toContain('被限流')
    const reads = queries('event').length
    ledger = true
    fireEvent.click(within(body).getByRole('button', { name: '重试' }))
    await waitFor(() => expect(sheet()?.textContent).not.toContain('读取调用账本出错'))
    expect(queries('event')).toHaveLength(reads + 1)
  } finally {
    vi.useRealTimers()
  }
})

test('the note about changed thresholds belongs to the event it was seen on: another event opened later starts clean', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    const bump = (v: unknown): unknown => (typeof v === 'number' ? v + 1 : v !== null && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, bump(x)])) : v)
    let n = 0
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, {
      event: async (id: string) => {
        const d = await world.event(id)
        return n++ === 0 ? d : { ...d, events_config: bump(d.events_config) as typeof d.events_config }
      },
    })
    await opened()
    await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
    await waitFor(() => expect(sheet()?.textContent).toContain('阈值'))
    await act(() => router.navigate({ to: '/accounts', search: { ev: EVENT_IDS.relay } } as never))
    await waitFor(() => expect(sheet()?.textContent).toContain('上游中断'))
    await tick()
    expect(sheet()?.textContent).not.toContain('阈值')
  } finally {
    vi.useRealTimers()
  }
})

test('an event that is not there is said once and not read again', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    await mountApp(`/accounts?ev=${EVENT_IDS.gone}`)
    await opened()
    await waitFor(() => expect(sheet()?.textContent).toContain('该事件已不存在，回列表重查'))
    await act(async () => void (await vi.advanceTimersByTimeAsync(10_500)))
    expect(queries('event')).toHaveLength(1)
  } finally {
    vi.useRealTimers()
  }
})

test('Esc closes the panel and takes ev out of the address; back reopens it and back again closes it; focus returns to the band button that led to it', async () => {
  await mountApp('/accounts')
  await settled()
  const button = (): HTMLElement => rowOf('deepseek-b').querySelector('button') as HTMLElement
  await waitFor(() => expect(button()).not.toBeNull())
  const start = entries()
  press(button())
  await tick()
  press(within(document.querySelector('.pop') as HTMLElement).getByRole('link', { name: '查看这件事' }))
  const panel = await opened()
  expect(document.activeElement).toBe(panel)
  expect(search().ev).toBe(EVENT_IDS.relay)
  fireEvent.keyDown(panel, { key: 'Escape' })
  await tick()
  expect(sheet()).toBeNull()
  expect(search().ev).toBeUndefined()
  expect(where()).toBe('/admin/accounts')
  expect(document.activeElement).toBe(button())
  await act(async () => router.history.back())
  await waitFor(() => expect(sheet()).not.toBeNull())
  expect(search().ev).toBe(EVENT_IDS.relay)
  await act(async () => router.history.back())
  await waitFor(() => expect(sheet()).toBeNull())
  expect(where()).toBe('/admin/accounts')
  expect(entries()).toBe(start + 2)
})

test('from the title link on a call, Esc returns focus to that link', async () => {
  await mountApp('/calls/100006')
  await settled()
  const link = (): HTMLElement => main().querySelector('.evcall [data-event-open]') as HTMLElement
  await waitFor(() => expect(link()).not.toBeNull())
  link().focus()
  press(link())
  const panel = await opened()
  fireEvent.keyDown(panel, { key: 'Escape' })
  await tick()
  expect(sheet()).toBeNull()
  expect(document.activeElement).toBe(link())
})

test('with the panel open, a popover opens and its text is pressed without closing it, and its link swaps the event in one step and moves focus into the panel', async () => {
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`)
  await settled()
  const panel = await opened()
  await waitFor(() => expect(panel.textContent).toContain('glm-spare'))
  const button = rowOf('deepseek-b').querySelector('button') as HTMLElement
  const start = entries()
  press(button)
  await tick()
  expect(sheet()).not.toBeNull()
  const pop = document.querySelector('.pop') as HTMLElement
  press(within(pop).getByText('熔断'))
  await tick()
  expect(sheet()).not.toBeNull()
  expect(entries()).toBe(start)
  expect(search().ev).toBe(EVENT_IDS.rate)
  press(within(pop).getByRole('link', { name: '查看这件事' }))
  await tick()
  expect(entries()).toBe(start + 1)
  expect(search().ev).toBe(EVENT_IDS.relay)
  await waitFor(() => expect(sheet()?.textContent).toContain('deepseek-b'))
  expect(sheet()?.contains(document.activeElement)).toBe(true)
  expect(document.querySelector('.pop')).toBeNull()
})

test('a table row pressed while the panel is open goes to its page in one step, the panel closes, and back returns to the panel', async () => {
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`)
  await settled()
  await opened()
  const start = entries()
  const cell = rowOf('glm-main').querySelectorAll('td')[1] as HTMLElement
  press(cell)
  await waitFor(() => expect(where()).toBe('/admin/accounts/glm-main'))
  await tick()
  expect(entries()).toBe(start + 1)
  expect(sheet()).toBeNull()
  expect(document.activeElement).toBe(document.body)
  await act(async () => router.history.back())
  await waitFor(() => expect(sheet()).not.toBeNull())
  expect(where()).toBe(`/admin/accounts?ev=${EVENT_IDS.rate}`)
})

test('every state of the panel is worded: reading, a link that is not one, an event that is gone, and the ledger failing', async () => {
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: () => new Promise(() => undefined) })
  await opened()
  expect(sheet()?.textContent).toContain('正在读取')
  await leaveApp()
  await mountApp('/accounts?ev=not-an-event')
  await opened()
  expect(sheet()?.textContent).toContain('这个事件链接不对')
  expect(queries('event')).toEqual([])
  await leaveApp()
  await mountOverHttp(`/accounts?ev=${EVENT_IDS.gone}`)
  await opened()
  await waitFor(() => expect(sheet()?.textContent).toContain('该事件已不存在，回列表重查'))
  await leaveApp()
  for (const [code, words] of [['ledger_unavailable', '调用账本没有启用'], ['ledger_not_ready', '调用账本正在启动扫描'], ['ledger_failed', '读取调用账本出错']] as const) {
    await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: () => Promise.reject({ code, status: 503 }) })
    await opened()
    await waitFor(() => expect(sheet()?.textContent).toContain(words))
    await leaveApp()
  }
})

test('swapping the event shows the new one reading and nothing of the old one', async () => {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => (release = r))
  const event = async (id: string) => (id === EVENT_IDS.relay ? (await gate, world.event(id)) : world.event(id))
  await mountApp(`/accounts?ev=${EVENT_IDS.rate}`, { event: event as AdminApi['event'] })
  await opened()
  await waitFor(() => expect(sheet()?.textContent).toContain('glm-spare'))
  await act(() => router.navigate({ to: '.', search: { ev: EVENT_IDS.relay } } as never))
  await waitFor(() => expect(sheet()?.textContent).toContain('正在读取'))
  expect(sheet()?.textContent).not.toContain('glm-spare')
  release()
  await waitFor(() => expect(sheet()?.textContent).toContain('deepseek-b'))
})

test('a first-byte event lists its accounts and has no spans', async () => {
  await mountApp(`/accounts?ev=${EVENT_IDS.slow}`)
  const panel = await opened()
  await waitFor(() => expect(panel.textContent).toContain('glm-main'))
  expect(panel.querySelectorAll('.evpath li')).toHaveLength(1)
  expect(panel.querySelector('.evpath')?.textContent).not.toMatch(/冷却|熔断|凭据锁定/)
})

test('"needs you" reads the status the navigation reads, so a call page that reads no accounts still says it, and the calls page reads its accounts once', async () => {
  await mountApp(`/calls/100006?ev=${EVENT_IDS.lock}`)
  const panel = await opened()
  await waitFor(() => expect(panel.querySelector('.sheet__sub')?.textContent).toContain('要你处理'))
  expect(queries('accounts')).toEqual([])
  await leaveApp()
  await mountApp(`/calls?ev=${EVENT_IDS.lock}`)
  await opened()
  await settled()
  await waitFor(() => expect(queries('accounts')).toHaveLength(1))
})

test('the panel in English', async () => {
  const { setLang } = await import('../../i18n')
  setLang('en')
  try {
    await mountApp(`/accounts?ev=${EVENT_IDS.relay}`)
    const panel = await opened()
    await waitFor(() => expect(panel.textContent).toContain('Course'))
    expect(panel.textContent).toContain('Failure policy')
    expect(screen.getByRole('button', { name: 'Close' })).toBeTruthy()
  } finally {
    setLang('zh-CN')
  }
})

import '../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../data/api'
import { EVENT_IDS } from '../../mock/contract/events'
import { createWorld } from '../../mock/contract/world'
import { leaveApp, main, mountApp, queries, search, settled, where } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const RELAY = EVENT_IDS.relay
const chip = (): HTMLElement | null => main().querySelector<HTMLElement>('.fchip')
const waitChip = async (): Promise<HTMLElement> => {
  await waitFor(() => expect(chip()?.textContent).not.toContain('正在读取'))
  return chip() as HTMLElement
}
const via = (c: HTMLElement): HTMLElement | null => c.querySelector('.fchip__via')
const clearButton = (c: HTMLElement): HTMLElement => within(c).getByRole('button', { name: '清除 事件' })

test.each([
  [`event=${RELAY}`, '事件 deepseek-v4-pro 上游中断', true, ['event']],
  [`event=${RELAY}&event_impact=absorbed`, '事件 deepseek-v4-pro 上游中断 · 出错后救回', true, ['event', 'event_impact']],
  ['event=none', '不属于任何事件', false, ['event']],
  ['event_impact=absorbed', '事件影响 · 出错后救回', false, ['event_impact']],
] as const)('the tag of %s reads "%s", has a way to the event only when there is one, and its clear button removes what it stands for', async (query, text, hasVia, gone) => {
  await mountApp(`/calls?${query}`)
  await settled()
  const c = await waitChip()
  expect(c.textContent).toContain(text)
  expect(via(c) !== null).toBe(hasVia)
  const wanted = Object.fromEntries(new URLSearchParams(query))
  for (const call of queries('calls')) for (const k of Object.keys(wanted)) expect(String(call[k] ?? ''), k).toBe(wanted[k])
  fireEvent.click(clearButton(c))
  await waitFor(() => expect(chip()).toBeNull())
  for (const k of gone) expect(search()[k], k).toBeUndefined()
  const last = queries('calls').at(-1) as Record<string, unknown>
  for (const k of gone) expect(last[k], k).toBeUndefined()
})

test('the way through opens the panel of the event', async () => {
  await mountApp(`/calls?event=${RELAY}`)
  const c = await waitChip()
  fireEvent.click(via(c) as HTMLElement)
  await waitFor(() => expect(search().ev).toBe(RELAY))
  await waitFor(() => expect(document.querySelector('.evsheet')).not.toBeNull())
})

test('the tag in English', async () => {
  const { setLang } = await import('../../i18n')
  setLang('en')
  try {
    await mountApp('/calls?event_impact=absorbed')
    await settled()
    const c = await waitChip()
    expect(c.textContent).toContain('Event impact · Recovered after failures')
    await act(async () => void 0)
  } finally {
    setLang('zh-CN')
  }
})

async function moreFilters(): Promise<HTMLElement> {
  fireEvent.click(await screen.findByRole('button', { name: /更多筛选/ }))
  return (await screen.findAllByRole('dialog')).find((d) => d.classList.contains('pop')) as HTMLElement
}

test('choosing "not in any event" in the more filters drops the impact and the page is not stopped; choosing "all" drops both', async () => {
  await mountApp(`/calls?event=${RELAY}&event_impact=absorbed&period=all`)
  await settled()
  const pop = await moreFilters()
  const select = within(pop).getByLabelText('事件') as HTMLSelectElement
  expect([...select.options].map((o) => o.text)).toEqual(['全部', '这件事', '不属于任何事件'])
  fireEvent.change(select, { target: { value: 'none' } })
  await waitFor(() => expect(search().event).toBe('none'))
  expect(search().event_impact).toBeUndefined()
  await waitFor(() => expect(queries('calls').at(-1)).toMatchObject({ event: 'none' }))
  expect(queries('calls').at(-1)).not.toHaveProperty('event_impact')
  expect(main().textContent).not.toContain('清除筛选')
  fireEvent.change(within(pop).getByLabelText('事件'), { target: { value: '' } })
  await waitFor(() => expect(search().event).toBeUndefined())
  expect(search().event_impact).toBeUndefined()
  expect(where()).toContain('period=all')
})

test('the "this event" choice is offered only when the address names an event', async () => {
  await mountApp('/calls')
  await settled()
  const pop = await moreFilters()
  expect([...(within(pop).getByLabelText('事件') as HTMLSelectElement).options].map((o) => o.text)).toEqual(['全部', '不属于任何事件'])
})

test('the time pill says "all time" for the whole ledger and gives way to 24 hours or seven days', async () => {
  await mountApp(`/calls?event=${RELAY}&period=all`)
  await settled()
  const pill = (): HTMLElement => main().querySelector('.fpill') as HTMLElement
  await waitFor(() => expect(main().textContent).toContain('全部时间'))
  fireEvent.pointerDown(within(main()).getByRole('button', { name: /全部时间/ }), { button: 0, ctrlKey: false, pointerType: 'mouse' })
  fireEvent.click((await screen.findAllByRole('menuitem')).find((i) => /24/.test(i.textContent ?? '')) as HTMLElement)
  await waitFor(() => expect(search().period).toBe('24h'))
  expect(main().textContent).not.toContain('全部时间')
  expect(pill()).not.toBeNull()
})

test('a call that belongs to an event says which, what it was there, and how many calls were like it; one that belongs to none says nothing', async () => {
  await mountApp('/calls/100006')
  await settled()
  const line = (): HTMLElement | null => main().querySelector<HTMLElement>('.evcall')
  await waitFor(() => expect(line()?.textContent).toContain('属于'))
  expect(line()?.textContent).toContain('deepseek-v4-pro 上游中断')
  expect(line()?.textContent).toContain('这次出错后救回')
  const like = within(line() as HTMLElement).getByRole('link', { name: '看同样出错后救回的调用（1）' })
  expect(like.getAttribute('href')).toBe(`/admin/calls?event=${RELAY}&event_impact=absorbed&period=all`)
  const parts = [...(line()?.querySelectorAll(':scope > .phrases > .phrases__part') ?? [])]
  expect(parts.map((p) => p.querySelector(':scope > .phrases__dot') !== null)).toEqual([false, true, true])
  expect(line()?.textContent).toBe('属于 deepseek-v4-pro 上游中断 · 这次出错后救回 · 看同样出错后救回的调用（1）')
  await leaveApp()
  await mountApp('/calls/100081')
  await settled()
  expect(line()).toBeNull()
  await leaveApp()
  await mountApp('/calls/100006', { call: async (id) => ({ ...(await world.call(id)), events: null }) as never })
  await settled()
  expect(line()).toBeNull()
})

test('a call that is still going reads its events once while the call itself is read again, and its link asks for the calls still going', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  try {
    const call: AdminApi['call'] = async (id, process) => ({ ...(await world.call(id, process)), events: [{ id: EVENT_IDS.rate, impact: 'moved' }] }) as never
    await mountApp('/calls/100081', { call })
    await waitFor(() => expect(main().querySelector('.evcall')?.textContent).toContain('属于'))
    await act(async () => void (await vi.advanceTimersByTimeAsync(9_000)))
    expect(queries('call').length).toBeGreaterThanOrEqual(4)
    expect(queries('event')).toHaveLength(1)
    const like = within(main()).getByRole('link', { name: /看同样转到别的账号的调用/ })
    expect(like.getAttribute('href')).toBe(`/admin/calls?event=${EVENT_IDS.rate}&event_impact=moved&result=running`)
  } finally {
    vi.useRealTimers()
  }
})

test('when the event cannot be read the line says it belongs to one, and when it is gone it says so and gives no link', async () => {
  const call: AdminApi['call'] = async (id, process) => ({ ...(await world.call(id, process)), events: [{ id: EVENT_IDS.rate, impact: 'waited' }] }) as never
  await mountApp('/calls/100006', { call, event: () => Promise.reject({ code: 'ledger_failed', status: 503 }) })
  await waitFor(() => expect(main().querySelector('.evcall')?.textContent).toContain('属于一件账号池的事'))
  expect(main().querySelector('.evcall a')).toBeNull()
  await leaveApp()
  await mountApp('/calls/100006', { call, event: () => Promise.reject({ code: 'event_not_found', status: 404 }) })
  await waitFor(() => expect(main().querySelector('.evcall')?.textContent).toBe('所属的事已不存在'))
  expect(main().querySelector('.evcall a')).toBeNull()
})

test('the tag of a vanished event says so and the list stays', async () => {
  await mountApp(`/calls?event=${EVENT_IDS.gone}`, { event: () => Promise.reject({ code: 'event_not_found', status: 404 }) })
  await settled()
  await waitFor(() => expect(chip()?.textContent).toContain('已不存在的事件'))
  expect(main().textContent).not.toContain('清除筛选')
})

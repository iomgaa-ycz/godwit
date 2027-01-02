import '../../i18n'
import { fireEvent, renderHook, waitFor, within } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { afterEach, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type Capabilities } from '../../data/contract'
import { recover } from '../../data/poll'
import { createWorld } from '../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, withoutLedger } from '../../mock/harness'
import { useOneScreen, wholeRows } from './fit'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld()
const needy = { now: true }
const quietly: Partial<AdminApi> = {
  callsStats: async (q) => {
    const answer = await world.callsStats(q)
    return q.dimension === 'key_id' ? { ...answer, groups: [] } : answer
  },
  accounts: async () => {
    const all = await world.accounts()
    return { ...all, accounts: all.accounts.filter((a) => needy.now || !a.needs_person) }
  },
}
const tabs = () => within(main()).getAllByRole('tab')
const chosen = () => tabs().find((t) => t.getAttribute('aria-selected') === 'true')?.textContent
const panel = () => within(main()).getByRole('tabpanel')

test('with something to do the page opens on it and its tab counts it; a tab the user picks stays picked', async () => {
  needy.now = true
  await mountApp('/', quietly)
  await settled()
  fireEvent.click(within(panel()).getByRole('button', { name: /^显示其余 \d+ 项$/ }))
  const rows = panel().querySelectorAll('.attn__row').length
  expect(tabs().map((t) => t.textContent)).toEqual([`要你处理${rows}`, '最近的事'])
  expect(chosen()).toBe(`要你处理${rows}`)
  fireEvent.mouseDown(tabs()[1])
  expect(chosen()).toBe('最近的事')
  expect(panel().querySelectorAll('.evrow')).toHaveLength(5)
  const reads = asked.accounts.length
  recover()
  await waitFor(() => expect(asked.accounts.length).toBeGreaterThan(reads))
  await settled()
  expect(chosen()).toBe('最近的事')
})

test('with nothing to do the page opens on what happened, and a later need is counted without taking the page over', async () => {
  needy.now = false
  await mountApp('/', quietly)
  await settled()
  expect(chosen()).toBe('最近的事')
  needy.now = true
  recover()
  await waitFor(() => expect(tabs()[0].textContent).toMatch(/^要你处理\d+$/))
  expect(chosen()).toBe('最近的事')
  fireEvent.mouseDown(tabs()[0])
  expect(panel().querySelectorAll('.attn__row').length).toBeGreaterThan(0)
  needy.now = false
  recover()
  await waitFor(() => expect(tabs()[0].textContent).toBe('要你处理'))
  expect(panel().textContent).toBe('此刻没有要你处理的事')
})

test('without events, or without the gateway, one of the two stands alone under its own title, and without a ledger it takes the whole width', async () => {
  needy.now = false
  const lacking = (over: Partial<Capabilities>): Capabilities => ({ ...SINGLE_ADMIN_CAPABILITIES, ...over })
  for (const [caps, title, alone] of [
    [lacking({ features: { ...SINGLE_ADMIN_CAPABILITIES.features, events: false } }), '要你处理', false],
    [lacking({ permissions: SINGLE_ADMIN_CAPABILITIES.permissions.filter((p) => p !== 'gateway.read') }), '最近的事', false],
    [withoutLedger(SINGLE_ADMIN_CAPABILITIES), '要你处理', true],
  ] as const) {
    await mountApp('/', quietly, caps)
    await settled()
    const left = main().querySelector('.ov-lower__left') as HTMLElement
    expect(within(main()).queryAllByRole('tab')).toEqual([])
    expect([...left.querySelectorAll('h2')].map((h) => h.textContent)).toEqual([title])
    expect(main().querySelector('.ov-lower.is-single') !== null).toBe(alone)
    await leaveApp()
  }
})

test('the page is one screen from 1024 by 680 on, in the script as in the styles', () => {
  const asks = (media: string, [width, height]: readonly [number, number]) => [...media.matchAll(/min-(width|height): (\d+)px/g)].every(([, side, px]) => (side === 'width' ? width : height) >= Number(px))
  const queries: string[] = []
  const fits = (size: readonly [number, number]) => {
    vi.stubGlobal('matchMedia', (media: string) => (queries.push(media), { matches: asks(media, size), media, addEventListener() {}, removeEventListener() {} }))
    return renderHook(() => useOneScreen()).result.current
  }
  expect(([[1024, 680], [1023, 680], [1024, 679], [1440, 900]] as const).map(fits)).toEqual([true, false, false, true])
  expect(new Set(queries).size).toBe(1)
  expect(readFileSync('src/pages/home/home.css', 'utf8')).toContain(`@media ${queries[0]} {`)
  vi.unstubAllGlobals()
})

test('a list shows only the rows that fit whole', () => {
  const bottoms = [40, 80, 120]
  expect([0, 39, 40, 79.6, 119, 120, 500].map((room) => wholeRows(bottoms, room))).toEqual([0, 0, 1, 2, 2, 3, 3])
  expect(wholeRows([], 100)).toBe(0)
})

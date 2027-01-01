import '../../i18n'
import { render } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES } from '../../data/contract'
import { leaveApp, main, MEMBER_CAPABILITIES, mountApp, settled, withPricing } from '../../mock/harness'
import type { ColumnSlotItem } from '../../runtime'
import { mergedHeader, slotColumns } from './slot-columns'

vi.setConfig({ testTimeout: 30_000 })
beforeEach(() => void vi.spyOn(console, 'error').mockImplementation(() => {}))
afterEach(async () => {
  await leaveApp()
  vi.restoreAllMocks()
})

type Item = ColumnSlotItem<string, { unit: string }>
const item = (id: string, header: Item['header']): Item => ({ id, order: 1, header, cell: (row, { unit }) => `${row} ${unit}` })
const ITEMS = [item('a', ({ unit }) => `A in ${unit}`), item('b', ({ unit }) => { if (unit === 'bad') throw new Error('no such unit'); return `B in ${unit}` })]
const Heads = ({ unit }: { unit: string }) => <>{slotColumns(ITEMS, { unit }).map((c) => <p key={c.key}>{c.header}</p>)}</>
const Merged = ({ unit, items = ITEMS }: { unit: string; items?: Item[] }) => <p>{mergedHeader('own', items, { unit })}</p>

test('a head is given what the cells of its table are given, and one that breaks leaves the others, until the table changes', () => {
  const { container, rerender } = render(<Heads unit="CNY" />)
  const said = () => [...container.querySelectorAll('p')].map((p) => p.textContent)
  expect(said()).toEqual(['A in CNY', 'B in CNY'])
  rerender(<Heads unit="bad" />)
  expect(said()).toEqual(['A in bad', '此区块暂时无法显示'])
  rerender(<Heads unit="USD" />)
  expect(said()).toEqual(['A in USD', 'B in USD'])
})

test('a merged head keeps its own name first and gives each of the others a line, broken or not; with no others it is the name alone', () => {
  const { container, rerender } = render(<Merged unit="bad" />)
  expect(container.querySelector('.crow')?.firstChild?.textContent).toBe('own')
  expect([...container.querySelectorAll('.crow > .crow__line')].map((e) => e.textContent)).toEqual(['A in bad', '此区块暂时无法显示'])
  rerender(<Merged unit="CNY" items={[]} />)
  expect(container.innerHTML).toBe('<p>own</p>')
})

const ADMIN = SINGLE_ADMIN_CAPABILITIES
test.each([
  ['/calls', withPricing(ADMIN), ['用量 · 入 → 出', '花费']],
  ['/calls/refused', withPricing(ADMIN), ['用量 · 入 → 出', '花费']],
  ['/my/calls', withPricing(MEMBER_CAPABILITIES), ['用量 · 入 → 出', '参考花费']],
  ['/calls', ADMIN, ['用量 · 入 → 出']],
  ['/my/calls', MEMBER_CAPABILITIES, ['用量 · 入 → 出']],
] as const)('on a phone the last head of %s has the lines its cells have', async (path, caps, lines) => {
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  await mountApp(path, {}, caps)
  await settled()
  const heads = [...main().querySelectorAll('thead th')]
  expect(heads).toHaveLength(2)
  const head = heads[1].querySelector('.crow')
  expect(head ? [...head.childNodes].map((n) => n.textContent) : [heads[1].textContent]).toEqual(lines)
  const extra = [...main().querySelectorAll('tbody tr:first-child td:last-child .crow > .crow__line')].slice(1)
  expect(extra).toHaveLength(lines.length - 1)
})

test('on a phone a CallsTable without rates keeps its single original head', async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  await mountApp('/kit', {}, withPricing(ADMIN))
  await settled()
  const heads = [...main().querySelectorAll('thead th')].filter((th) => th.textContent?.includes('用量'))
  expect(heads.length).toBeGreaterThan(0)
  expect(heads.every((th) => th.querySelector('.crow') === null)).toBe(true)
})

import '../../../i18n'
import { fireEvent, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES, type StatsMetrics } from '../../../data/contract'
import { createWorld } from '../../../mock/contract/world'
import { leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld({ pricing: 'on' })
const mountProject = async (patch: Partial<StatsMetrics>, rate: 'live' | 'builtin' | 'config' = 'live') => {
  const rated = createWorld({ pricing: 'on', rate })
  await mountApp('/projects/alpha', { callsStats: async (q) => { const a = await rated.callsStats(q); return { ...a, total: { ...a.total, ...patch } } } }, withPricing(SINGLE_ADMIN_CAPABILITIES))
  await settled()
}
const hero = () => main().querySelector('.proj-hero__left') as HTMLElement
const metric = () => hero().querySelector('.proj-kpis')?.lastElementChild as HTMLElement
const held = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  return document.querySelector('.figcard') as HTMLElement
}
const card = () => held(metric().querySelector('.display-40 .figure'))
const gaps = (of: HTMLElement) => [...of.querySelectorAll('a[href^="/admin"]')].map((a) => [a.textContent, a.getAttribute('href')])

test('a project shows what it spent, what the blocked failures cost, and links each gap to its own calls', async () => {
  await mountProject({ cost_micros: 10_000_000, blocked_cost_micros: 1_000_000, unpriced_calls: 2, list_unpriced_calls: 5, cost_missing_calls: 3 })
  expect(metric().querySelector('.display-40')?.textContent).toBe('至少 ¥66.60')
  expect(metric().textContent).toContain('其中挡下的失败 至少 ¥6.66')
  const shown = card()
  expect(gaps(shown)).toEqual([
    ['2 个调用没有价格', '/admin/calls?project=alpha&pricing_status=unpriced'],
    ['另有 3 个调用没有可用记录，不在合计内', '/admin/calls?project=alpha&cost_missing=1'],
  ])
  await waitFor(() => expect(shown.textContent).toContain('套餐账号按官方 API 价折算'))
  expect(hero().textContent).not.toMatch(/个调用没有|汇率|估算|欧洲央行/)
})

test('a complete total has no gap, and no blocked failure costs exactly nothing', async () => {
  await mountProject({ cost_micros: 10_000_000, blocked_cost_micros: 0, blocked_failures: 0, unpriced_calls: 0, cost_missing_calls: 0 })
  expect(metric().textContent).toBe('花费¥66.60其中挡下的失败 ¥0.00')
  expect(gaps(card())).toEqual([])
})

test.each([
  [{ cost_micros: null, unpriced_calls: 2, cost_missing_calls: 0 }, '没有价格'],
  [{ cost_micros: null, unpriced_calls: 0, cost_missing_calls: 2 }, '没有可用记录'],
  [{ cost_micros: 0, unpriced_calls: 0, cost_missing_calls: 0, usage: {} }, '没有用量'],
  [{ cost_micros: null, unpriced_calls: 0, cost_missing_calls: 0 }, '—'],
])('a project without an amount says %o as words, never as a zero', async (patch, words) => {
  await mountProject(patch)
  expect(metric().querySelector('.proj-kpi__val-row')?.textContent).toBe(words)
  expect(metric().textContent).not.toMatch(/¥|挡下/)
})

test.each([['live', 1], ['builtin', 1], ['config', 0]] as const)('a %s rate has %i links to the central bank behind the project spend', async (rate, links) => {
  await mountProject({}, rate)
  expect([...card().querySelectorAll(`a[href="${ECB_RATES_URL}"]`)].map((a) => a.getAttribute('href'))).toEqual(Array(links).fill(ECB_RATES_URL))
})

test('the amounts come from the statistics of the page', async () => {
  const { total } = await world.callsStats({ project: 'alpha', period: '7d' })
  await mountProject({})
  expect(metric().querySelector('.display-40')?.textContent).toContain(((Math.floor((total.cost_micros ?? 0) * 6.66 / 10_000)) / 100).toFixed(2))
})

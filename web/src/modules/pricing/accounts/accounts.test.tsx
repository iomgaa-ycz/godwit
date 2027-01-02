import '../../../i18n'
import { fireEvent, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import { SINGLE_ADMIN_CAPABILITIES } from '../../../data/contract'
import { createWorld } from '../../../mock/contract/world'
import { leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const FULL = { unpriced_calls: 0, list_unpriced_calls: 0, cost_missing_calls: 0 }
const SPENT: Record<string, object> = {
  'glm-main': { ...FULL, cost_micros: 1_000_000 },
  'glm-spare': { ...FULL, cost_micros: 1_000_000, unpriced_calls: 2, cost_missing_calls: 1 },
  'minimax-a': { ...FULL, cost_micros: null, unpriced_calls: 3 },
  'deepseek-a': { ...FULL, cost_micros: null, cost_missing_calls: 1 },
  'deepseek-b': { ...FULL, cost_micros: 0, usage: {} },
}
const mountAccounts = async (rate: 'live' | 'builtin' | 'config' = 'live', over: Partial<AdminApi> = {}) => {
  const world = createWorld({ pricing: 'on', rate })
  const callsStats: AdminApi['callsStats'] = async (q) => {
    const a = await world.callsStats(q)
    return q.dimension === 'account' ? { ...a, groups: Object.entries(SPENT).map(([key, patch]) => ({ ...a.total, buckets: [], ...patch, key })) } : a
  }
  await mountApp('/accounts', { callsStats, ...over }, withPricing(SINGLE_ADMIN_CAPABILITIES))
  await settled()
}
const cell = (id: string) => main().querySelector(`tbody a[href="/admin/accounts/${id}"]`)?.closest('tr')?.lastElementChild as HTMLElement

const held = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  return document.querySelector('.figcard') as HTMLElement
}
const behind = (trigger: Element | null | undefined): HTMLElement => {
  const card = held(trigger).cloneNode(true) as HTMLElement
  fireEvent.click(trigger as Element)
  return card
}
const said = (id: string) => [...behind(cell(id).querySelector('.figure')).querySelectorAll('strong, dt, dd, li')].map((e) => e.textContent)

test('each account has its 24-hour spend, right-aligned, with what it consists of and the calls that leave it incomplete one press away', async () => {
  await mountAccounts()
  expect([...main().querySelectorAll('thead th')].at(-1)?.textContent).toBe('24 小时花费')
  expect(cell('glm-main').className).toContain('num')
  expect(cell('glm-main').textContent).toBe('¥6.66')
  expect(cell('glm-spare').textContent).toBe('至少 ¥6.66')
  expect(said('glm-main').slice(0, 7)).toEqual(['24 小时花费', '花费', '¥6.66', '参考花费', expect.stringMatching(/^¥[\d.]+$/), '已计价的调用', expect.stringMatching(/^[\d,]+$/)])
  expect(Number(said('glm-main')[6]?.replaceAll(',', '')) - Number(said('glm-spare')[6]?.replaceAll(',', ''))).toBe(3)
  expect(cell('glm-spare').querySelector('a')).toBeNull()
  expect([...behind(cell('glm-spare').querySelector('.figure')).querySelectorAll('a[href^="/admin"]')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
    ['2 个调用没有价格', '/admin/calls?account=glm-spare&period=24h&pricing_status=unpriced'],
    ['另有 1 个调用没有可用记录，不在合计内', '/admin/calls?account=glm-spare&period=24h&cost_missing=1'],
  ])
  expect(['minimax-a', 'deepseek-a', 'deepseek-b', 'custom-a'].map((id) => cell(id).textContent)).toEqual(['没有价格', '没有可用记录', '没有用量', '—'])
  expect(['minimax-a', 'deepseek-b', 'custom-a'].map((id) => cell(id).querySelector('.figure') !== null)).toEqual([true, false, false])
  expect(main().textContent).not.toMatch(/汇率|估算|不是套餐实付|欧洲央行/)
})

test.each([['live', 1], ['builtin', 1], ['config', 0]] as const)('a %s rate has %i links to the central bank behind the spend of an account', async (rate, links) => {
  await mountAccounts(rate)
  const card = held(cell('glm-main').querySelector('.figure'))
  await waitFor(() => expect(card.textContent).toContain('不是套餐实付'))
  expect([...card.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toEqual(Array(links).fill(ECB_RATES_URL))
})

test('statistics that cannot be read are said to be unread, not shown as no spend', async () => {
  await mountAccounts('live', { callsStats: () => Promise.reject({ code: 'ledger_failed', status: 500 }) })
  await waitFor(() => expect(cell('glm-main').textContent).toBe('读取失败'))
  expect(cell('glm-main').querySelector('.figure')).toBeNull()
})

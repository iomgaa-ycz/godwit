import '../../../i18n'
import { waitFor } from '@testing-library/react'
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

test('each account has its 24-hour spend, right-aligned, with the calls that leave it incomplete', async () => {
  await mountAccounts()
  expect([...main().querySelectorAll('thead th')].at(-1)?.textContent).toBe('24 小时花费')
  expect(cell('glm-main').className).toContain('num')
  expect(cell('glm-main').querySelector('.tnum')?.textContent).toBe('¥6.66')
  expect(cell('glm-spare').querySelector('.tnum')?.textContent).toBe('至少 ¥6.66')
  expect([...cell('glm-spare').querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
    ['2 个调用没有价格', '/admin/calls?account=glm-spare&period=24h&pricing_status=unpriced'],
    ['1 个调用没有可用记录，不在合计内', '/admin/calls?account=glm-spare&period=24h&cost_missing=1'],
  ])
  expect(['minimax-a', 'deepseek-a', 'deepseek-b', 'custom-a'].map((id) => cell(id).firstElementChild?.textContent)).toEqual(['没有价格', '没有可用记录', '没有用量', '—'])
})

test.each([['live', 1], ['builtin', 1], ['config', 0]] as const)('a %s rate has %i links to the central bank under the accounts', async (rate, links) => {
  await mountAccounts(rate)
  await waitFor(() => expect(main().querySelector('.pricing-note')?.textContent).toContain('不是套餐实付'))
  expect([...main().querySelectorAll('.pricing-note a')].map((a) => a.getAttribute('href'))).toEqual(Array(links).fill(ECB_RATES_URL))
})

test('statistics that cannot be read are said to be unread, not shown as no spend', async () => {
  await mountAccounts('live', { callsStats: () => Promise.reject({ code: 'ledger_failed', status: 500 }) })
  await waitFor(() => expect(cell('glm-main').textContent).toBe('读取失败'))
  expect(main().querySelector('.pricing-note')).toBeNull()
})

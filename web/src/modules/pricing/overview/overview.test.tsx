import '../../../i18n'
import { waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type CallsStatsView } from '../../../data/contract'
import { createWorld, type WorldScript } from '../../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const ADMIN = withPricing(SINGLE_ADMIN_CAPABILITIES)
const NO_ACCOUNTS = { accounts: async () => ({ snapshot_at: '2026-12-17T00:00:00.000Z', discovery_storage: 'file' as const, accounts: [] }) }
const world = createWorld({ pricing: 'on' })
const noneRefused = (over: Partial<CallsStatsView['total']> = {}): Partial<AdminApi> => ({
  callsStats: async (q) => {
    const answer = await world.callsStats(q)
    return { ...answer, groups: q.dimension === 'key_id' ? [] : answer.groups, total: { ...answer.total, ...over } }
  },
})
const home = async (script: Pick<WorldScript, 'pricing' | 'rate'> = {}, over: Partial<AdminApi> = {}, caps = ADMIN) => {
  await mountApp('/', over, caps, script)
  await settled()
}
const spend = () => main().querySelector('.spend-now') as HTMLElement
const attention = () => main().querySelector('.ov-lower__left') as HTMLElement
const figures = () => [...spend().querySelectorAll('dd')].map((e) => e.textContent)
const credits = () => spend().querySelectorAll(`a[href="${ECB_RATES_URL}"]`)

describe('spend on the overview', () => {
  test('without pricing there is no amount and nothing asks for one', async () => {
    await home({}, {}, SINGLE_ADMIN_CAPABILITIES)
    expect(spend()).toBeNull()
    expect(asked.pricing).toBeUndefined()
  })

  test('what was spent, what the caught failures took, and every count of calls that is missing from it opens those calls', async () => {
    await home()
    await waitFor(() => expect(spend().querySelectorAll('a').length).toBeGreaterThan(2))
    expect([...spend().querySelectorAll('dt')].map((e) => e.textContent)).toEqual(['花费', '其中花在挡下的失败上'])
    for (const figure of figures()) expect(figure).toMatch(/^至少 ¥[\d,]+\.\d\d$/)
    expect([...spend().querySelectorAll('.spend-now__gaps a')].map((a) => a.getAttribute('href'))).toEqual(['/admin/calls?pricing_status=unpriced', '/admin/calls?cost_missing=1'])
    expect(spend().querySelector('.pricing-note')?.textContent).toContain('套餐账号按官方 API 价折算，不是套餐实付')
    expect(spend().querySelector('dd .tone-bad, dd .tone-warn, svg')).toBeNull()
  })

  test.each([
    ['live', true],
    ['builtin', true],
    ['config', false],
    ['none', false],
  ] as const)('with a %s rate the central bank is credited: %s', async (rate, credited) => {
    await home({ rate })
    await waitFor(() => expect(spend().textContent).toContain('金额为估算'))
    expect(credits()).toHaveLength(credited ? 1 : 0)
    expect(spend().textContent?.includes('欧洲央行')).toBe(credited)
  })

  test('nothing spent is a quiet zero, and with no plan account the plan is not spoken of', async () => {
    await home({}, { ...NO_ACCOUNTS, ...noneRefused({ cost_micros: 0, blocked_cost_micros: 0, blocked_failures: 0, unpriced_calls: 0, list_unpriced_calls: 0, cost_missing_calls: 0 }) })
    await waitFor(() => expect(figures()).toEqual(['¥0.00', '¥0.00']))
    expect(spend().querySelectorAll('dd.is-zero')).toHaveLength(2)
    expect(spend().querySelectorAll('.spend-now__gaps a')).toHaveLength(0)
    expect(spend().textContent).not.toContain('套餐')
  })

  test('blocked spend is exact with zero failures or one priced failure, and keeps the plan note when accounts cannot be read', async () => {
    await home({}, { ...noneRefused({ cost_micros: 5_000_000, blocked_cost_micros: 0, blocked_failures: 0, unpriced_calls: 2, cost_missing_calls: 0 }), accounts: () => Promise.reject({ code: 'internal_error', status: 500 }) })
    await waitFor(() => expect(figures()).toEqual(['至少 ¥33.30', '¥0.00']))
    expect(spend().querySelectorAll('dd.is-zero')).toHaveLength(1)
    expect(spend().querySelector('.pricing-note')?.textContent).toContain('套餐账号按官方 API 价折算')
    await leaveApp()
    await home({}, { ...NO_ACCOUNTS, ...noneRefused({ cost_micros: 5_000_000, blocked_cost_micros: 413_010, blocked_failures: 1, unpriced_calls: 2, cost_missing_calls: 0 }) })
    await waitFor(() => expect(figures()).toEqual(['至少 ¥33.30', '¥2.75']))
    await leaveApp()
    await home({}, { ...NO_ACCOUNTS, ...noneRefused({ cost_micros: 5_000_000, blocked_cost_micros: 0, blocked_failures: 1, unpriced_calls: 2, cost_missing_calls: 0 }) })
    await waitFor(() => expect(figures()).toEqual(['至少 ¥33.30', '至少 ¥0.00']))
    expect(spend().querySelectorAll('dd.is-zero')).toHaveLength(0)
  })
})

describe('models without a price among what needs attention', () => {
  test('they are one row that leads to the prices, and there is none once all have one', async () => {
    await home({ pricing: 'unpriced' }, { ...NO_ACCOUNTS, ...noneRefused(), pricing: createWorld({ pricing: 'unpriced' }).pricing })
    await waitFor(() => expect(attention().querySelectorAll('.attn__row')).toHaveLength(1))
    const row = attention().querySelector('.attn__row') as HTMLElement
    expect(row.textContent).toContain('2 个模型没有价格')
    expect(row.textContent).toContain('MiniMax-M3、qwen3-coder-plus')
    expect([...row.querySelectorAll('.attn__sub .mono')].map((e) => e.textContent)).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
    expect(within(row).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/admin/settings?section=pricing', '/admin/settings?section=pricing'])
    await leaveApp()
    await home({}, { ...NO_ACCOUNTS, ...noneRefused() })
    await waitFor(() => expect(attention().textContent).toContain('没有要你处理的事'))
  })

  test('while the prices are being read, and when they cannot be, the page does not say that all is clear', async () => {
    await mountApp('/', { ...NO_ACCOUNTS, ...noneRefused(), pricing: () => new Promise(() => {}) }, ADMIN)
    await waitFor(() => expect(attention().querySelector('[aria-busy="true"]')).not.toBeNull())
    expect(attention().textContent).not.toContain('没有要你处理的事')
    await leaveApp()
    await home({}, { ...NO_ACCOUNTS, ...noneRefused(), pricing: () => Promise.reject({ code: 'internal_error', status: 500 }) })
    await waitFor(() => expect(attention().textContent).toContain('价格表没读到'))
    expect(attention().textContent).not.toContain('没有要你处理的事')
  })
})

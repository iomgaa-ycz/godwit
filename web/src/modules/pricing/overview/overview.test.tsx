import '../../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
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
const spend = () => within(main()).queryByRole('group', { name: '花费' })
const headline = () => spend()?.querySelector('.display-40')?.textContent
const open = async () => {
  fireEvent.click(await waitFor(() => within(spend() as HTMLElement).getByRole('button')))
  const card = screen.getByRole('dialog')
  await waitFor(() => expect(card.textContent).not.toContain('—'))
  return card
}
const sums = (card: HTMLElement) => [...card.querySelectorAll('dd')].map((e) => e.textContent)
const links = (card: HTMLElement) => within(card).queryAllByRole('link').map((a) => a.getAttribute('href'))

describe('spend on the overview', () => {
  test('without pricing there is no amount, no gap where it would stand, and nothing asks for one', async () => {
    await home({}, {}, SINGLE_ADMIN_CAPABILITIES)
    expect(spend()).toBeNull()
    expect(main().querySelectorAll('.ov-kpis > *')).toHaveLength(2)
    expect(asked.pricing).toBeUndefined()
  })

  test('the amount stands with the figures at the top, and what it is made of waits behind it', async () => {
    await home()
    await waitFor(() => expect(headline()).toMatch(/^至少 ¥[\d,]+\.\d\d$/))
    expect(spend()?.parentElement?.className).toBe('ov-kpis')
    expect(spend()?.textContent).toBe(`花费${headline()}`)
    expect(within(main()).queryByText(/折算|估算|没有价格/)).toBeNull()
    expect(asked.callsStats.some((q) => (q as { pricing_status?: string }).pricing_status === 'priced')).toBe(false)
    const card = await open()
    expect([...card.querySelectorAll('dt')].map((e) => e.textContent)).toEqual(['总花费', '其中花在挡下的失败上', '已计价的调用'])
    const priced = await world.callsStats({ dimension: 'total', pricing_status: 'priced', period: 'last:7d' } as never)
    expect(sums(card)).toEqual([expect.stringMatching(/^至少 ¥/), expect.stringMatching(/^至少 ¥/), String(priced.total.calls)])
    expect(links(card)).toEqual(['/admin/calls?pricing_status=unpriced', '/admin/calls?cost_missing=1', ECB_RATES_URL])
    expect(card.textContent).toContain('套餐账号按官方 API 价折算，不是套餐实付')
  })

  test.each([
    ['live', true],
    ['builtin', true],
    ['config', false],
    ['none', false],
  ] as const)('with a %s rate the central bank is credited: %s', async (rate, credited) => {
    await home({ rate })
    const card = await open()
    expect(card.textContent).toContain('金额为估算')
    expect(links(card).filter((href) => href === ECB_RATES_URL)).toHaveLength(credited ? 1 : 0)
    expect(card.textContent?.includes('欧洲央行')).toBe(credited)
  })

  test('nothing spent is a quiet zero, and with no plan account the plan is not spoken of', async () => {
    await home({}, { ...NO_ACCOUNTS, ...noneRefused({ cost_micros: 0, blocked_cost_micros: 0, blocked_failures: 0, unpriced_calls: 0, list_unpriced_calls: 0, cost_missing_calls: 0 }) })
    await waitFor(() => expect(headline()).toBe('¥0.00'))
    const card = await open()
    expect(sums(card).slice(0, 2)).toEqual(['¥0.00', '¥0.00'])
    expect(links(card)).toEqual([ECB_RATES_URL])
    expect(card.textContent).not.toContain('套餐')
  })

  test('blocked spend is exact with zero failures or one priced failure, and keeps the plan note when accounts cannot be read', async () => {
    const some = { cost_micros: 5_000_000, unpriced_calls: 2, cost_missing_calls: 0 }
    await home({}, { ...noneRefused({ ...some, blocked_cost_micros: 0, blocked_failures: 0 }), accounts: () => Promise.reject({ code: 'internal_error', status: 500 }) })
    const card = await open()
    expect(sums(card).slice(0, 2)).toEqual(['至少 ¥33.30', '¥0.00'])
    expect(card.textContent).toContain('套餐账号按官方 API 价折算')
    for (const [blocked, shown] of [[413_010, '¥2.75'], [0, '至少 ¥0.00']] as const) {
      await leaveApp()
      await home({}, { ...NO_ACCOUNTS, ...noneRefused({ ...some, blocked_cost_micros: blocked, blocked_failures: 1 }) })
      expect(sums(await open()).slice(0, 2)).toEqual(['至少 ¥33.30', shown])
    }
  })
})

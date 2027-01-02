import '../../../i18n'
import { waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import { SINGLE_ADMIN_CAPABILITIES } from '../../../data/contract'
import { createWorld, type WorldScript } from '../../../mock/contract/world'
import { leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const ADMIN = withPricing(SINGLE_ADMIN_CAPABILITIES)
const NO_ACCOUNTS = { accounts: async () => ({ snapshot_at: '2026-12-17T00:00:00.000Z', discovery_storage: 'file' as const, accounts: [] }) }
const world = createWorld({ pricing: 'on' })
const noneRefused = (): Partial<AdminApi> => ({
  callsStats: async (q) => {
    const answer = await world.callsStats(q)
    return { ...answer, groups: q.dimension === 'key_id' ? [] : answer.groups }
  },
})
const home = async (script: Pick<WorldScript, 'pricing' | 'rate'> = {}, over: Partial<AdminApi> = {}) => {
  await mountApp('/', over, ADMIN, script)
  await settled()
}
const attention = () => main().querySelector('.ov-lower__left') as HTMLElement

describe('models without a price among what needs attention', () => {
  test('they are one row that leads to the prices, and there is none once all have one', async () => {
    await home({ pricing: 'unpriced' }, { ...NO_ACCOUNTS, ...noneRefused(), pricing: createWorld({ pricing: 'unpriced' }).pricing })
    await waitFor(() => expect(attention().querySelectorAll('.attn__row')).toHaveLength(1))
    const row = attention().querySelector('.attn__row') as HTMLElement
    expect(row.textContent).toContain('2 个模型没有价格')
    expect(row.textContent).not.toContain('pricing.models')
    expect(row.textContent).toContain('MiniMax-M3、qwen3-coder-plus')
    expect([...row.querySelectorAll('.attn__sub .mono')].map((e) => e.textContent)).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
    expect(within(row).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/admin/settings?section=pricing#unpriced', '/admin/settings?section=pricing#unpriced'])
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

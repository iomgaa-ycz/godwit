import '../../i18n'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { QuotaPeek } from '../../components/data/QuotaPeek'
import { SINGLE_ADMIN_CAPABILITIES } from '../../data/contract'
import { leaveApp, main, mountApp, settled, TEAM_ADMIN_CAPABILITIES, withBudgets, withPricing } from '../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const window = (name: 'interval' | 'weekly' | 'balance', used_percent: number, resets_at: string | null = null) => ({ name, used_percent, resets_at, span_seconds: name === 'interval' ? 18_000 : null })
const lines = () => [...screen.getByRole('dialog').querySelectorAll('strong, dt, dd')].map((e) => e.textContent)

test('each window of a quota says what is used, what is left and when it starts over, and no share is rounded to none or to all', () => {
  render(<QuotaPeek windows={[window('interval', 32.4, '2026-12-17T03:00:00.000Z'), window('weekly', 99.6), window('balance', 0.2)]}>额度</QuotaPeek>)
  fireEvent.click(screen.getByRole('button', { name: '额度' }))
  expect(lines()).toEqual(['上游额度', '5 小时窗口', '已用 32%，剩 68%', '重置时间', expect.stringMatching(/\d\d:\d\d$/), '每周窗口', '已用 >99%，剩 <1%', '余额', '已用 <1%，剩 >99%'])
  cleanup()
  expect(render(<QuotaPeek windows={[]}>额度</QuotaPeek>).container.innerHTML).toBe('额度')
})

test.each([
  ['with everything on', withBudgets(withPricing(TEAM_ADMIN_CAPABILITIES)), 8],
  ['without prices and budgets', SINGLE_ADMIN_CAPABILITIES, 6],
] as const)('the kit shows one example of each card: %s', async (_, caps, n) => {
  await mountApp('/kit', {}, caps)
  await settled()
  const triggers = () => [...main().querySelectorAll<HTMLElement>('button.figure')]
  await waitFor(() => expect(triggers().length).toBe(n))
  for (const trigger of triggers()) {
    fireEvent.click(trigger)
    expect(lines().length).toBeGreaterThan(2)
    fireEvent.click(trigger)
  }
})

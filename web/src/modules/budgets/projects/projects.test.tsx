import '../../../i18n'
import { fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { Capabilities } from '../../../data/contract'
import { ECB_RATES_URL } from '../../../components/money/RateNote'
import { leaveApp, main, mountApp, settled, TEAM_ADMIN_CAPABILITIES, withBudgets, withoutLedger, withPricing } from '../../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const ADMIN = withBudgets(TEAM_ADMIN_CAPABILITIES)
const mount = async (caps: Capabilities, path = '/projects/beta') => {
  await mountApp(path, {}, caps)
  await settled()
  await waitFor(() => expect(main().textContent).toContain('团队额度'))
}
const list = () => main().querySelector('.brules') as HTMLElement
const items = () => [...list().querySelectorAll<HTMLElement>('.brule')]
const named = (name: string) => items().find((i) => i.querySelector('.brule__name')?.textContent === name) ?? expect.unreachable(name)

test.each([
  ['with statistics', withPricing(ADMIN), '.proj-hero', true],
  ['without a ledger', withPricing(withoutLedger(ADMIN)), '.lone-metrics', false],
])('%s a project shows its own budgets and those of the whole gateway, the pressing ones first', async (_, caps, at, hasCalls) => {
  await mount(caps)
  expect(list().closest(at)).not.toBeNull()
  expect(main().querySelector(`${at} .proj-kpis a[href="/admin/budgets?project=beta"]`)?.textContent).toBe('5 条额度')
  expect(main().querySelector(`${at} .proj-kpi__sub .tone-warn`)?.textContent).toContain('1 条快满了')
  expect(items().map((i) => i.querySelector('.brule__name')?.textContent)).toEqual(['用户 lin，项目 beta · 全部模型', '项目 beta · 全部模型', '全站 · 全部模型', '全站 · 全部模型'])
  fireEvent.click(within(list()).getByRole('button', { name: '还有 1 条' }))
  expect(named('项目 beta · glm-*').querySelector('a')?.getAttribute('href')).toBe('/admin/budgets?rule=bud_betaglms')
  expect(list().textContent?.includes('两处的数不同')).toBe(hasCalls)
  expect(list().textContent).not.toMatch(/余额|用户 wei/)
})

test('a budget shows the real share in amber, an estimate, the rate behind an amount, and what observing would refuse', async () => {
  await mount(withPricing(ADMIN))
  const week = named('项目 beta · 全部模型')
  expect(week.textContent).toMatch(/快满了每周参考花费 · 管理员≈ ¥201\.80 \/ ¥221\.78 已用 91\.0%/)
  expect(week.textContent).toContain('金额偏低：3 次尝试没有参考价')
  const watched = named('用户 lin，项目 beta · 全部模型')
  expect(watched.textContent).toMatch(/标准 token.*已用 133\.3%.*如果执行，本周期会拒绝 17 次$/)
  expect([week, watched].map((i) => i.querySelector('.bar')?.className)).toEqual(['bar bar--warn', 'bar bar--warn'])
  expect(list().querySelector('.tone-bad, .bar--bad')).toBeNull()
  expect(main().querySelectorAll(`.pricing-note a[href="${ECB_RATES_URL}"]`)).toHaveLength(1)
  expect(list().querySelector('.pricing-note a')).toBeNull()
  expect(list().textContent).toContain('按官方价估算，不是账单')
})

test('with pricing off an amount keeps its own currency and says why it cannot count', async () => {
  await mount(ADMIN)
  expect(main().querySelector('.proj-kpi__sub .tone-warn')?.textContent).toContain('2 条不能计量')
  expect(items()[0]?.textContent).toMatch(/不能计量.*US\$.*计价没有启用，这条额度不能计量.*命中的新调用会被拒绝/)
})

test('a project without a budget says so, and an answer that failed is not taken for none', async () => {
  const none = await import('../../../mock/contract/world').then((m) => m.createWorld({ budgets: 'empty' }))
  await mountApp('/projects/beta', { budgets: none.budgets }, ADMIN)
  await waitFor(() => expect(main().querySelector('.proj-kpis')?.textContent).toContain('团队额度没有设额度'))
  expect(list()).toBeNull()
  await leaveApp()
  await mountApp('/projects/beta', { budgets: () => Promise.reject({ code: 'internal_error', status: 500 }) }, withoutLedger(ADMIN))
  await waitFor(() => expect(main().querySelector('.lone-metrics .empty-line')?.textContent).toBeTruthy())
  expect(main().textContent).not.toContain('没有设额度')
})

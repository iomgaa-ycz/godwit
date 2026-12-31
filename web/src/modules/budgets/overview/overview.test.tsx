import '../../../i18n'
import { act, fireEvent, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import type { Budget, BudgetsAnswer } from '../../../data'
import { createWorld } from '../../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, TEAM_ADMIN_CAPABILITIES, withBudgets } from '../../../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const ADMIN = withBudgets(TEAM_ADMIN_CAPABILITIES)
const answer = await createWorld({ budgets: 'on', pricing: 'on' }).budgets()
const CLEAR = { rules: [], unpriced_models: [], count_log: { storage: 'file', write_errors: 0, last_error_at: null, failing_since: null } } as const
const rule = (id: string, patch: Partial<Budget> = {}): Budget => ({ ...(answer.rules.find((r) => r.id === id) ?? expect.unreachable(id)), ...patch })
const QUIET: Partial<AdminApi> = {
  accounts: async () => ({ snapshot_at: answer.snapshot_at, discovery_storage: 'file', accounts: [] }),
  callsStats: async (q) => ({ ...(await createWorld().callsStats(q)), groups: [] }),
}
const home = async (patch: Partial<BudgetsAnswer>) => {
  await mountApp('/', { ...QUIET, budgets: async () => ({ ...answer, ...CLEAR, rules: [], unpriced_models: [], ...patch }) }, ADMIN)
  await settled()
}
const attention = () => main().querySelector('.ov-lower__left') as HTMLElement
const rows = () => [...attention().querySelectorAll<HTMLElement>('.attn__row')]
const hrefs = (el: HTMLElement) => within(el).getAllByRole('link').map((a) => a.getAttribute('href'))

describe('budgets among what needs attention', () => {
  test('one that is used up is named with its owner and its reset, and an observed one stands last and says that nothing is refused', async () => {
    await home({ unpriced_models: [{ model: 'm', upstream_models: ['up'] }], rules: [rule('bud_linwatch'), rule('bud_linday00'), rule('bud_keyadmin', { managed_by: 'member', cap_reached: true }), rule('bud_betaweek'), rule('bud_mineold0', { cap_reached: true, target_missing: true })] })
    await waitFor(() => expect(attention().textContent).toContain('Key workstation'))
    fireEvent.click(within(attention()).getByRole('button', { name: '显示其余 1 项' }))
    expect(rows().map((r) => r.querySelector('.attn__body')?.textContent)).toEqual(['用户 lin · 全部模型 · 每天调用次数 已满', 'Key workstation · 全部模型 · 每周标准 token 已满', '1 个模型缺少全局参考价，执行中的参考花费额度会拒绝调用', '用户 lin，项目 beta · 全部模型 · 每周标准 token 已超出，只观察，不拒绝调用'])
    rows()[2]?.remove()
    expect(rows().map((r) => r.querySelector('.attn__sub')?.textContent)).toEqual([
      expect.stringMatching(/^管理员 · 命中的新调用会被拒绝 · .*重置$/),
      expect.stringMatching(/^成员自管 · 命中的新调用会被拒绝 · .*重置$/),
      expect.stringMatching(/^管理员 · 如果执行，本周期会拒绝 17 次 · .*重置$/),
    ])
    expect(rows().map((r) => new Set(hrefs(r)))).toEqual(['bud_linday00', 'bud_keyadmin', 'bud_linwatch'].map((id) => new Set([`/admin/budgets?rule=${id}`])))
  })

  test('models without a list price name the upstream models and the keys to write, and lead to the prices', async () => {
    const bare = (n: number) => ({ model: `m-${n}`, upstream_models: n === 1 ? ['up-a', 'up-b'] : [`up-${n}`] })
    await home({ rules: [rule('bud_weimonth')], unpriced_models: [1, 2, 3, 4, 5].map(bare) })
    const row = rows()[0] as HTMLElement
    expect(rows()).toHaveLength(1)
    expect(row.textContent).toContain('5 个模型缺少全局参考价，执行中的参考花费额度会拒绝调用')
    expect(row.textContent).toContain('m-1：上游模型 up-a、up-b 没有参考价，在配置里写 pricing.models.up-a、pricing.models.up-b')
    expect(row.textContent).toMatch(/m-3：.*另外 2 个见团队额度上游模型全都缺价时才拒绝。补齐全局参考价后，计价与额度同步恢复/)
    expect(row.textContent).not.toMatch(/m-4|pricing\.accounts|账号价/)
    expect(hrefs(row)).toEqual(['/admin/budgets', '/admin/settings?section=pricing'])
    for (const patch of [{ unpriced: 'allow' as const }, { rules: [rule('bud_weimonth', { enforce: false })] }]) {
      await leaveApp()
      await home({ rules: [rule('bud_weimonth')], unpriced_models: [bare(2)], ...patch })
      expect(rows()[0]?.textContent).toMatch(/^1 个模型缺少全局参考价，花费按 0 计入额度.*调用照常放行/)
    }
  })

  test('budgets that cannot count are one row for each cause and effect', async () => {
    const broken = { problem: 'pricing_unavailable' } as const
    await home({ rules: [rule('bud_weimonth', { problem: 'currency_changed', cap_currency: 'EUR', enforce: false, cap_reached: true }), rule('all-month', broken), rule('bud_betaweek', broken)] })
    expect(rows().map((r) => r.textContent)).toEqual([expect.stringMatching(/^2 条额度不能计量.*启用 pricing 插件.*命中的新调用会被拒绝/), expect.stringMatching(/^1 条额度不能计量.*记账币种已不是 EUR.*照常放行/)])
    expect(rows().map((r) => hrefs(r)[0])).toEqual(['/admin/budgets?metric=list_cost', '/admin/budgets?rule=bud_weimonth'])
  })

  test('counts that cannot be written say since when and how often, and are quiet once writes succeed again', async () => {
    await home({ count_log: { storage: 'file', write_errors: 12, last_error_at: '2026-12-17T07:59:00Z', failing_since: '2026-12-17T07:50:00Z' } })
    expect(rows()[0]?.textContent).toMatch(/额度计数写不进记录文件.*开始失败，累计 12 次写入错误。重启后会少计这段用量；若网关配置 on_write_error: deny，命中的新调用会返回 503/)
    expect(hrefs(rows()[0] as HTMLElement)).toEqual(['/admin/budgets', '/admin/budgets'])
    await leaveApp()
    await home({ count_log: { storage: 'file', write_errors: 12, last_error_at: '2026-12-17T07:59:00Z', failing_since: null } })
    await waitFor(() => expect(attention().textContent).toContain('没有要你处理的事'))
  })

  test('while the budgets are being read, and when they cannot be, the page does not say that all is clear', async () => {
    await mountApp('/', { ...QUIET, budgets: () => new Promise(() => {}) }, ADMIN)
    await waitFor(() => expect(attention().querySelector('[aria-busy="true"]')).not.toBeNull())
    expect(attention().textContent).not.toContain('没有要你处理的事')
    await leaveApp()
    await mountApp('/', { ...QUIET, budgets: () => Promise.reject({ code: 'internal_error', status: 500 }) }, ADMIN)
    await waitFor(() => expect(attention().textContent).toContain('团队额度没读到'))
    expect(attention().textContent).not.toContain('没有要你处理的事')
  })

  test('with budgets off nothing asks for them, and in English every word is there', async () => {
    await mountApp('/', QUIET, TEAM_ADMIN_CAPABILITIES)
    await settled()
    expect(asked.budgets).toBeUndefined()
    await leaveApp()
    await act(async () => void (await i18n.changeLanguage('en')))
    await home({ rules: [rule('bud_linday00')] })
    expect(rows()[0]?.textContent).toMatch(/^User lin · All models · Daily calls is used upAdministrator · New calls it covers are refused · resets .*See budget$/)
  })
})

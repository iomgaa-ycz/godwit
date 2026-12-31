import '../../../i18n'
import { fireEvent, waitFor, within } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import type { Budget, TeamKey } from '../../../data'
import { createWorld } from '../../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, TEAM_ADMIN_CAPABILITIES, withBudgets, withoutLedger, withPricing } from '../../../mock/harness'
import { coversKey } from '../shared/reach'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const ADMIN = withPricing(withBudgets(TEAM_ADMIN_CAPABILITIES))
const world = createWorld({ budgets: 'on', pricing: 'on' })
const { rules } = await world.budgets()
const { keys } = await world.teamKeys({ include_archived: true })
const key = (id: string, patch: Partial<TeamKey> = {}): TeamKey => ({ ...(keys.find((k) => k.id === id) ?? expect.unreachable(id)), ...patch })
const covering = (k: TeamKey, list: readonly Budget[] = rules) => list.filter((r) => coversKey(r, k)).map((r) => r.id).sort()
const section = () => within(main().querySelector('.keys-insp') as HTMLElement).getByRole('region', { name: '团队额度' })

test('a key is covered by its own budgets, those of its parent, its owner, its projects and the whole gateway', () => {
  expect(covering(key('key_lin_ci'))).toEqual(['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek', 'bud_keyadmin', 'bud_linday00', 'bud_linwatch', 'bud_mineci00', 'bud_minemain'])
  expect(covering(key('key_adm_ops'))).toEqual(['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek', 'bud_keyops00'])
  expect(covering(key('key_lin_main'))).not.toContain('bud_mineci00')
  expect(covering(key('key_lin_old'))).toContain('bud_mineold0')
  const personal = rules.slice(0, 1).map((r) => ({ ...r, project: '~lin' }))
  expect(covering(key('key_lin_main'), personal)).toHaveLength(1)
  expect(covering(key('key_lin_main', { no_project: 'reject' }), personal)).toEqual([])
})

test.each([
  ['key_lin_ci', 'a sibling', { key_id: 'key_adm_ops' }],
  ['key_lin_ci', 'its parent', { key_id: 'key_lin_main' }],
  ['key_lin_main', 'the whole gateway', { key_id: null }],
])('a pattern made to run for ever on %s costs nothing when it is set on %s', (id, _, target) => {
  const limited = key(id, { model_access: { all: false, models: ['a'.repeat(120)] } })
  const isNear = target.key_id !== 'key_adm_ops'
  const from = performance.now()
  for (const model_pattern of ['re:(([a-z0-9.-]+)+)+!', `re:${'.*'.repeat(26)}!`, `${'*'.repeat(60)}!`]) {
    const of = { ...rules[0], ...target, id: 'slow', project: null, user_id: null, model_pattern, matched_models: [], matched_model_count: 0 } as Budget
    expect(covering(limited, [of])).toEqual([])
    expect(covering(limited, [{ ...of, matched_models: ['A'.repeat(120)], matched_model_count: 1 }])).toEqual(isNear && model_pattern.startsWith('re:') ? ['slow'] : [])
  }
  expect(performance.now() - from).toBeLessThan(1000)
})

test('the detail of a derived key names who manages each budget, marks those of the parent and links to the page', async () => {
  await mountApp('/keys?key=key_lin_ci', {}, ADMIN)
  await settled()
  await waitFor(() => expect(section().textContent).toContain('9 条额度'))
  expect(within(section()).getByRole('link', { name: '在团队额度中查看' }).getAttribute('href')).toBe('/admin/budgets?key=key_lin_ci')
  fireEvent.click(within(section()).getByRole('button', { name: '还有 5 条' }))
  const items = [...section().querySelectorAll('.brule')].map((i) => i.textContent)
  expect(items[0]).toMatch(/^用户 lin · 全部模型已满每天调用次数 · 管理员222 \/ 222 次已用 100%/)
  expect(items.filter((i) => /^Key workstation.*设在上级 Key 上，两者共用/.test(i ?? ''))).toHaveLength(2)
  expect(items.find((i) => i?.startsWith('Key nightly'))).toMatch(/^Key nightly · glm-5\.3每 5 小时调用次数 · 成员自管/)
  expect(items.find((i) => /每月参考花费/.test(i ?? ''))).toContain('配置文件')
  expect(section().textContent).not.toMatch(/余额|账号额度/)
  expect(section().querySelector('.tone-bad, .bar--bad')).toBeNull()
})

test('it needs the feature and the permission, and not the ledger', async () => {
  for (const caps of [TEAM_ADMIN_CAPABILITIES, { ...ADMIN, permissions: ADMIN.permissions.filter((p) => p !== 'budgets.read_all') }]) {
    await mountApp('/keys?key=key_lin_main', {}, caps)
    await settled()
    expect(main().querySelector('.keys-insp')?.textContent).not.toContain('团队额度')
    expect(asked.budgets).toBeUndefined()
    await leaveApp()
  }
  await mountApp('/keys?key=key_lin_main', {}, withoutLedger(ADMIN))
  await waitFor(() => expect(section().querySelectorAll('.brule')).toHaveLength(4))
  expect(section().textContent).not.toContain('两处的数不同')
})

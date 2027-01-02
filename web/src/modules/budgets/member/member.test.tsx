import '../../../i18n'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { MyBudgetsAnswer, MyKeyDetail } from '../../../data'
import type { AdminApi } from '../../../data/api'
import type { Capabilities } from '../../../data/contract'
import { createWorld } from '../../../mock/contract/world'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, settled, withBudgets, withoutLedger, withPricing } from '../../../mock/harness'
import { pickForKey, pickForProject } from './pick'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const MEMBER = withPricing(withBudgets(MEMBER_CAPABILITIES))
const world = (script: Parameters<typeof createWorld>[0] = {}) => createWorld({ me: 'usr_lin', pricing: 'on', budgets: 'on', ...script })
const answer: MyBudgetsAnswer = await world().myBudgets()
const keys = (await world().myKeys({ include_archived: true })).keys
const keyOf = (id: string): MyKeyDetail => keys.find((k) => k.id === id) ?? expect.unreachable(id)
const ids = (rules: readonly { id: string }[]) => rules.map((r) => r.id)

const open = async (path: string, caps: Capabilities = MEMBER, over: Partial<AdminApi> = {}, script: Parameters<typeof mountApp>[3] = {}) => {
  await mountApp(path, over, caps, script)
  await settled()
  await waitFor(() => expect(main().querySelector('.mbud')).not.toBeNull())
}
const behind = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  const card = document.querySelector('.figcard')?.cloneNode(true) as HTMLElement
  fireEvent.click(trigger as Element)
  return card
}
const group = (name: string): HTMLElement => within(main()).getByRole('region', { name })
const items = (of: HTMLElement): HTMLElement[] => [...of.querySelectorAll<HTMLElement>('.mbud')]
const item = (words: RegExp): HTMLElement => items(main()).find((e) => words.test(e.textContent ?? '')) ?? expect.unreachable(String(words))
const unfold = () => {
  for (const b of within(main()).queryAllByRole('button', { name: /^还有 \d+ 条$/ })) fireEvent.click(b)
}
const press = (name: string | RegExp, at: HTMLElement = main()) => fireEvent.click(within(at).getByRole('button', { name }))
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
const onlyMine = () => expect(Object.keys(asked).filter((k) => k !== 'capabilities' && !/^(my|.*My[A-Z])/.test(k))).toEqual([])

describe('which budgets a page lists', () => {
  test('a project has its own and those that name no project, but none on a key', () => {
    const { own, shared } = pickForProject(answer, 'beta')
    expect(ids(own)).toEqual(['bud_linday00', 'bud_linregex', 'bud_linwatch'])
    expect(ids(shared)).toEqual(['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek'])
    expect(ids(pickForProject(answer, 'lab/eval').own)).toEqual(['bud_linday00', 'bud_linregex'])
    expect(ids(pickForProject(answer, 'lab/eval').shared)).toEqual(['all-month', 'bud_alltoken'])
  })

  test('a key has its own, those of its parent, and those of every project it may name', () => {
    const child = pickForKey(answer, keyOf('key_lin_ci'), true)
    expect([child.key, child.parent, child.personal, child.shared].map(ids)).toEqual([['bud_mineci00'], ['bud_keyadmin', 'bud_minemain'], ['bud_linday00', 'bud_linregex', 'bud_linwatch'], ['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek']])
    const elsewhere = pickForKey(answer, { ...keyOf('key_lin_ci'), bound_project: 'lab/eval' }, true)
    expect([elsewhere.personal, elsewhere.shared].map(ids)).toEqual([['bud_linday00', 'bud_linregex'], ['all-month', 'bud_alltoken']])
    const old = pickForKey(answer, keyOf('key_lin_old'), false)
    expect([old.key, old.parent, old.personal, old.shared].map(ids)).toEqual([['bud_mineold0'], [], [], []])
  })
})

describe('the progress of a member', () => {
  test.each([
    ['/my', true],
    ['/my', false],
    ['/my/projects/beta', true],
    ['/my/projects/beta', false],
  ])('%s puts own and shared side by side with numbers (ledger %s)', async (path, ledger) => {
    await open(path, ledger ? MEMBER : withoutLedger(MEMBER))
    unfold()
    const shared = group('共用额度')
    expect(shared.textContent).toContain('已用是所有人的合计，不是你一个人的')
    expect(items(shared)).toHaveLength(4)
    expect(shared.textContent).not.toMatch(/你已用|你用了/)
    const beta = item(/^项目共用 · beta快满了每周参考花费/)
    expect(beta.textContent).toMatch(/全部模型由管理员设置≈ ¥[\d.]+ \/ ¥[\d.]+已用 91\.0%.*重置在途 ¥[\d.]+其中 ¥[\d.]+ 为上游未报用量的估算/)
    expect(beta.querySelector('.bar--warn')).not.toBeNull()
    expect(item(/^全站共用计数中每天标准 token/).textContent).toMatch(/已用 27\.7%/)

    const own = group('我的额度')
    const [first] = items(own)
    expect(first?.textContent).toMatch(/^本人全部 Key已满每天调用次数全部模型由管理员设置222 \/ 222 次已用 100%.*重置已满，命中的新调用会被拒绝/)
    expect(item(/^本人，项目 beta只观察，已超出/).textContent).toContain('如果执行，本周期会拒绝 17 次')
    expect(main().textContent).not.toContain('余额')
    expect(main().querySelector('.mbuds .tone-bad, .mbuds .badge--red')).toBeNull()
    expect(main().textContent).not.toMatch(/欧洲央行|不是账单|两处的数不同|时区重置|×4/)
    const money = behind(beta.querySelector('.figure'))
    expect(money.textContent).toMatch(/汇率更新于.*按官方价估算，不是账单由欧洲央行/)
    expect(money.textContent).not.toContain('套餐')
    expect(money.textContent?.includes('两处的数不同')).toBe(ledger)
    expect(behind(item(/^全站共用计数中每天标准 token/).querySelector('.figure')).textContent).toMatch(/标准 token 按权重折算后相加：输入 ×1、输出 ×4、.*每天、每周、每月的额度按 Asia\/Shanghai 时区重置$/)
    expect(within(main().querySelector('.mbuds') as HTMLElement).queryByRole('button', { name: /^(修改|清零|删除)/ })).toBeNull()
    onlyMine()
  })

  test('an expression an administrator wrote is told by how many models it covers, and which', async () => {
    await open('/my')
    unfold()
    const hidden = item(/由管理员指定的 1 个模型/)
    expect(hidden.querySelector('.chip')?.textContent).toBe('claude-sonnet-5-5')
    expect(hidden.textContent).not.toMatch(/re:|gpt|只限高价模型|全部模型/)
  })

  test('a budget on a key that has expired says so and stands behind those that still count', async () => {
    const late = answer.own.filter((r) => r.key_id !== null && !r.target_missing).map((r) => (r.managed_by === 'member' ? { ...r, id: `${r.id}x`, key_id: 'key_lin_exp', cap_reached: true } : r))
    await open('/my', MEMBER, { myBudgets: async () => ({ ...answer, own: late }) })
    const own = items(group('我的额度')).map((e) => e.textContent)
    expect(own[0]).toMatch(/^Key workstation.*由管理员设置/)
    expect(own.slice(1)).toEqual([expect.stringMatching(/^Key demoKey 已到期.*自己设置.*Key 已到期，不再计入新调用/), expect.stringMatching(/^Key demoKey 已到期/)])
  })

  test('the budgets that need attention stand first and are never folded away', async () => {
    const full = answer.own.map((r) => ({ ...r, cap_reached: true, target_missing: false, problem: null }))
    await open('/my', MEMBER, { myBudgets: async () => ({ ...answer, own: full }) })
    expect(items(group('我的额度'))).toHaveLength(full.length)
    expect(items(group('共用额度'))).toHaveLength(3)
    press('还有 1 条')
    expect(items(group('共用额度'))).toHaveLength(4)
    press('收起')
    expect(items(group('共用额度'))[0]?.textContent).toContain('快满了')
  })

  test('with pricing off a budget in money says so, and the others still count', async () => {
    await open('/my', withBudgets(MEMBER_CAPABILITIES))
    unfold()
    expect(item(/^全站共用不能计量/).textContent).toMatch(/计价没有启用，这条额度不能计量。请联系管理员命中的新调用会被拒绝/)
    expect(item(/^全站共用计数中/).textContent).toMatch(/标准 token已用/)
  })

  test('without a budget there is a count and nothing more; a failed read says so and can be repeated', async () => {
    await mountApp('/my', {}, MEMBER, { budgets: 'empty' })
    await settled()
    await waitFor(() => expect(main().querySelector('.my-sums')?.textContent).toContain('团队额度0 条额度'))
    expect(main().querySelector('.mbuds')).toBeNull()
    await leaveApp()
    await mountApp('/my', { myBudgets: async () => Promise.reject({ code: 'internal_error', status: 500 }) }, MEMBER)
    await waitFor(() => expect(main().querySelector('.my-models > .empty-line')).not.toBeNull())
    expect(main().querySelector('.my-sums')?.textContent).toContain('团队额度—')
  })

  test('English has the same words', async () => {
    await act(async () => void (await i18n.changeLanguage('en')))
    await open('/my')
    expect(group('Shared budgets').textContent).toMatch(/Usage is the total of everybody, not yours alone.*Shared by project beta/)
    expect(group('My budgets').textContent).toContain('Set by an administrator')
  })
})

describe('the budgets of a key', () => {
  const MAIN = '/my/keys?key=key_lin_main'
  const mine = () => item(/备注：/)

  test('all that apply are listed, and only the one the member made can be changed', async () => {
    await open(MAIN)
    unfold()
    expect(['这把 Key 的额度', '我的额度', '共用额度'].map((n) => items(group(n)).length)).toEqual([2, 3, 4])
    const admins = items(main()).filter((e) => e.textContent?.includes('由管理员设置'))
    expect(admins).toHaveLength(8)
    for (const e of admins) expect(within(e).queryByRole('button', { name: /^(修改|清零|删除)/ })).toBeNull()
    expect(mine().textContent).toMatch(/自己设置.*备注：白天别用太多/)
    expect(within(mine()).getAllByRole('button').slice(1).map((b) => b.textContent)).toEqual(['修改', '清零', '删除'])
  })

  test('a new budget is made on this key alone, and shows at once', async () => {
    await open(MAIN)
    press('新建额度')
    expect(document.activeElement?.classList.contains('mbud-form')).toBe(true)
    for (const label of ['作用于', '用户', '项目']) expect(screen.queryByLabelText(label)).toBeNull()
    fireEvent.click(screen.getByRole('radio', { name: '指定模型' }))
    type('模型写法', 'GLM-*')
    expect(await screen.findByText('命中 1 个模型')).toBeTruthy()
    fireEvent.change(screen.getByLabelText('计什么'), { target: { value: 'requests' } })
    type('上限', '7')
    press('新建', screen.getByRole('form', { name: '新建额度' }))
    await waitFor(() => expect(items(group('这把 Key 的额度'))).toHaveLength(3))
    expect(queries('createMyBudget')).toEqual([{ key_id: 'key_lin_main', model_pattern: 'GLM-*', metric: 'requests', cap: 7, cycle: 'month', enforce: true, note: '' }])
    expect(screen.queryByRole('form')).toBeNull()
    expect(document.activeElement?.classList.contains('mbuds')).toBe(true)
    onlyMine()
  })

  test.each([
    ['raises', '9', { cap: 9_000_000 }],
    ['lowers', '1', { cap: 1_000_000 }],
  ])('a member %s the cap, stops enforcing and rewrites the note', async (_, cap, sent) => {
    await open(MAIN)
    press(/^修改/, mine())
    expect(screen.getByRole('form', { name: '修改额度' })).toBeTruthy()
    type('上限', cap)
    fireEvent.click(screen.getByRole('radio', { name: '只观察' }))
    type('备注', '改过')
    press('保存')
    await waitFor(() => expect(main().textContent).toContain('备注：改过'))
    expect(queries('updateMyBudget')).toEqual([{ id: 'bud_minemain', ...sent, enforce: false, note: '改过' }])
    expect(item(/备注：改过/).textContent).toMatch(/只观察/)
    onlyMine()
  })

  test('a reset and a deletion each say what they do and wait for a second press', async () => {
    await open(MAIN)
    press(/^清零/, mine())
    let dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toMatch(/清零“Key workstation · 全部模型 · 每天参考花费”？.*不能撤销/)
    press('取消', dialog)
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(asked.resetMyBudget).toBeUndefined()
    press(/^清零/, mine())
    press('清零', screen.getByRole('alertdialog'))
    await waitFor(() => expect(mine().textContent).toContain('已用 0%'))
    expect(queries('resetMyBudget')).toEqual([{ id: 'bud_minemain' }])

    press(/^删除/, mine())
    dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toContain('也不再限制命中的调用')
    press('删除', dialog)
    await waitFor(() => expect(items(group('这把 Key 的额度'))).toHaveLength(1))
    expect(queries('deleteMyBudget')).toEqual([{ id: 'bud_minemain' }])
    expect(document.activeElement).not.toBe(document.body)
    onlyMine()
  })

  test('a derived key shows the budgets of its parent, to be changed there', async () => {
    await open('/my/keys?key=key_lin_ci')
    const parent = group('上级 Key 的额度')
    expect(items(parent)).toHaveLength(2)
    expect(within(parent).queryByRole('button', { name: /^(修改|清零|删除)/ })).toBeNull()
    expect(within(parent).getAllByRole('link', { name: 'Key workstation' })[0]?.getAttribute('href')).toBe('/admin/my/keys?key=key_lin_main')
    expect(within(group('这把 Key 的额度')).getByRole('button', { name: /^修改/ })).toBeTruthy()
  })

  const stopped = (id: string): Partial<AdminApi> => ({
    myBudgets: async () => ({ ...answer, own: answer.own.map((r) => (r.managed_by === 'member' ? { ...r, key_id: id, target_missing: true } : r)) }),
  })
  test.each([
    ['disabled', 'key_lin_old', '&include_archived=true', {}],
    ['expired', 'key_lin_exp', '', stopped('key_lin_exp')],
  ])('on a %s key a budget can be deleted and nothing else', async (_, id, more, over) => {
    await open(`/my/keys?key=${id}${more}`, MEMBER, over)
    const [first] = items(group('这把 Key 的额度'))
    expect(within(first as HTMLElement).getAllByRole('button', { name: /^(修改|清零|删除)/ }).map((b) => b.textContent)).toEqual(['删除'])
    expect(within(main()).queryByRole('button', { name: '新建额度' })).toBeNull()
    expect(main().textContent).toContain('这把 Key 已停用或到期，只能删除上面的额度')
    press(/^删除/, first)
    press('删除', screen.getByRole('alertdialog'))
    await waitFor(() => expect(asked.deleteMyBudget).toHaveLength(1))
    onlyMine()
  })

  test('a live key under an expired parent takes no new budget either', async () => {
    const list = keys.map((k) => (k.id === 'key_lin_main' ? { ...k, status: 'expired' as const } : k))
    await open('/my/keys?key=key_lin_ci', MEMBER, { myKeys: async () => ({ ...(await world().myKeys({})), keys: list }) })
    await waitFor(() => expect(within(main()).queryByRole('button', { name: '新建额度' })).toBeNull())
    expect(within(group('这把 Key 的额度')).queryByRole('button', { name: /^修改/ })).toBeNull()
  })

  test('with pricing and the ledger off a budget in tokens can still be made', async () => {
    await open(MAIN, withoutLedger(withBudgets(MEMBER_CAPABILITIES)))
    press('新建额度')
    expect(screen.getByRole<HTMLOptionElement>('option', { name: '参考花费' }).disabled).toBe(true)
    type('上限', '1000')
    press('新建', screen.getByRole('form', { name: '新建额度' }))
    await waitFor(() => expect(queries('createMyBudget')[0]).toMatchObject({ key_id: 'key_lin_main', metric: 'tokens', cap: 1000 }))
  })
})

import '../../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import i18n from 'i18next'
import type { ReactElement } from 'react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { ECB_RATES_URL } from '../../../components/money/RateNote'
import { TooltipProvider } from '../../../components/ui/tooltip'
import type { AdminApi } from '../../../data/api'
import { injectBackend } from '../../../data/backend'
import { backend } from '../../../data/fake'
import type { Budget, BudgetsAnswer, MyBudgetsAnswer } from '../../../data'
import { TEAM_ADMIN_CAPABILITIES, withoutLedger } from '../../../mock/contract/samples'
import { createWorld } from '../../../mock/contract/world'
import { ConsoleRuntimeProvider } from '../../../runtime'
import { BudgetConfirm } from './BudgetConfirm'
import { BudgetForm } from './BudgetForm'
import { BudgetPeek } from './BudgetPeek'
import { bodyOf, capOf, capText, changesOf, draftOf, editOf, myBodyOf, problemsOf } from './form'
import { BudgetFacts, BudgetMeter, BudgetStatus } from './Meter'
import { BudgetModels, PatternPreview } from './Models'
import { ratesOf, scopeOf, stateOf, type AnyBudget, type Audience, type BudgetSettings } from './rules'
import { useBudgetWords } from './words'

const world = (script: Parameters<typeof createWorld>[0] = {}) => createWorld({ me: 'usr_lin', pricing: 'on', rate: 'live', budgets: 'on', ...script })
const admin: BudgetsAnswer = await world().budgets()
const member: MyBudgetsAnswer = await world().myBudgets()
const rule = (id: string): Budget => admin.rules.find((r) => r.id === id) ?? expect.unreachable(id)
const mine = (id: string): AnyBudget => [...member.own, ...member.shared].find((r) => r.id === id) ?? expect.unreachable(id)

afterEach(async () => {
  cleanup()
  injectBackend(null)
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const show = (node: ReactElement, caps = TEAM_ADMIN_CAPABILITIES): HTMLElement =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ConsoleRuntimeProvider registerModules={() => {}} capabilitiesOverride={caps}>
        <TooltipProvider>{node}</TooltipProvider>
      </ConsoleRuntimeProvider>
    </QueryClientProvider>,
  ).container
const text = (node: ReactElement): string => {
  cleanup()
  return show(node).textContent ?? ''
}
const behind = (node: ReactElement, caps?: typeof TEAM_ADMIN_CAPABILITIES): string[] => {
  cleanup()
  show(node, caps)
  fireEvent.click(screen.getByRole('button'))
  return [...screen.getByRole('dialog').querySelectorAll('dt, dd, li')].map((e) => e.textContent ?? '')
}
function Name({ of, audience }: { of: AnyBudget; audience: Audience }) {
  return <>{useBudgetWords(audience, new Map([['key_lin_ci', 'lin-ci']])).name(of)}</>
}
function Said({ of, audience, unpriced = 'deny' }: { of: AnyBudget; audience: Audience; unpriced?: 'deny' | 'allow' }) {
  return <>{useBudgetWords(audience).said(of, unpriced).join('|')}</>
}

describe('the words of a budget', () => {
  test('a scope reads the same from all three shapes, and a shared total is never called the own use of a member', () => {
    expect(['all-month', 'bud_betaweek', 'bud_linday00', 'bud_keyadmin'].map((id) => [scopeOf(rule(id)), scopeOf(mine(id))])).toEqual([['global', 'global'], ['project', 'project'], ['user', 'user'], ['key', 'key']])
    expect(text(<Name of={mine('all-month')} audience="member" />)).toMatch(/^全站共用 · 全部模型 · 每月参考花费$/)
    expect(text(<Name of={mine('bud_betaweek')} audience="member" />)).toMatch(/^项目共用 · beta · /)
    expect(text(<Name of={rule('bud_linday00')} audience="admin" />)).toMatch(/^用户 lin · /)
    expect(text(<Name of={mine('bud_mineci00')} audience="member" />)).toMatch(/^Key lin-ci · /)
    expect(text(<Name of={mine('bud_linregex')} audience="member" />)).toContain('由管理员指定的 1 个模型')
  })

  test('a member is sent to an administrator about the budgets of one, and told how to replace their own', () => {
    const broken = { problem: 'currency_changed' as const, cap_currency: 'EUR' }
    expect(text(<Said of={{ ...mine('all-month'), ...broken }} audience="member" />)).toMatch(/^记账币种已不是 EUR，这条额度不能计量。请联系管理员\|/)
    expect(text(<Said of={{ ...mine('bud_minemain'), ...broken }} audience="member" />)).toMatch(/请按现在的币种另建一条，再删除这条\|/)
  })

  test('the state is the first that holds, and each says what happens to new calls', () => {
    const base = { ...rule('bud_betaweek'), target_missing: false, problem: null, cap_reached: false, backfilling: false, enforce: true, used: 1, cap: 10 }
    const states: [Partial<Budget>, string][] = [
      [{ target_missing: true, problem: 'pricing_unavailable' }, 'gone'],
      [{ problem: 'currency_changed', cap_reached: true }, 'broken'],
      [{ cap_reached: true, backfilling: true }, 'full'],
      [{ cap_reached: true, enforce: false }, 'over'],
      [{ backfilling: true, used: 8 }, 'near'],
      [{ enforce: false, used: 8 }, 'almost'],
      [{ backfilling: true, used: 7 }, 'backfilling'],
      [{ used: 7 }, 'counting'],
      [{ enforce: false }, 'watching'],
    ]
    expect(states.map(([patch]) => stateOf({ ...base, ...patch }))).toEqual(states.map(([, state]) => state))
    expect(text(<Said of={rule('bud_linwatch')} audience="admin" />)).toBe('如果执行，本周期会拒绝 17 次')
    const bare = { ...base, enforce: false, would_reject_calls: 7, unpriced_attempts: 7 }
    expect(text(<Said of={bare} audience="admin" />)).toBe('如果执行，本周期会拒绝 7 次（含缺少参考价）')
    expect(text(<Said of={bare} audience="admin" unpriced="allow" />)).toBe('如果执行，本周期会拒绝 7 次')
    expect(text(<BudgetStatus rule={{ ...bare, used: 9 }} />)).toBe('只观察，快满了')
    const broken = { ...base, problem: 'currency_changed' as const, cap_currency: 'EUR' }
    expect(text(<Said of={broken} audience="admin" />)).toMatch(/记账币种已不是 EUR.*\|命中的新调用会被拒绝$/)
    expect(text(<Said of={broken} audience="admin" unpriced="allow" />)).toMatch(/花费按 0 计入$/)
    expect(text(<Said of={{ ...broken, enforce: false }} audience="member" />)).toMatch(/请联系管理员\|命中的调用照常放行/)
  })
})

describe('how much of it is used', () => {
  const meter = (of: AnyBudget, settings: BudgetSettings = admin) => <BudgetMeter rule={of} settings={settings} audience="admin" />

  test('the real share is shown past the cap, in amber and never red, and an estimate is marked', () => {
    const over = { ...rule('all-month'), used: 24_600_000, cap: 20_000_000, estimated: 1_000_000, cap_reached: true }
    const el = show(meter(over))
    expect(el.textContent).toMatch(/^≈ ¥163\.84 \/ ¥133\.20已用 123\.0%$/)
    expect(el.querySelector('.bar--warn .bar__fill')?.getAttribute('style')).toContain('width: 100%')
    expect(text(meter({ ...over, used: 0, cap: 0, estimated: 0 }))).toContain('已用 100%')
    expect(text(<BudgetStatus rule={over} />)).toBe('已满')
  })

  test('an amount in another currency than the ledger keeps its own and is not converted', () => {
    const old = { ...rule('all-month'), used: 1_500_000, cap: 3_000_000, estimated: 0, cap_currency: 'EUR' }
    expect(text(meter(old))).toMatch(/€1\.50 \/ €3\.00/)
    expect(ratesOf(admin, old).display_currency).toBeNull()
    expect(behind(<BudgetPeek rule={old} settings={admin} topics={['money']} plan>x</BudgetPeek>).slice(4)).toEqual(['按官方价估算，不是账单', '套餐账号按官方 API 价折算，不是套餐实付'])
  })

  test('the figures themselves are the one button of a meter, whatever it counts, and the unit stays in sight', () => {
    for (const [id, words] of [['bud_alltoken', / 标准 token$/], ['bud_linday00', /^222 \/ 222 次$/], ['all-month', /^≈ ¥[\d.]+ \/ ¥[\d.]+$/]] as const) {
      cleanup()
      show(meter(rule(id)))
      expect(screen.getByRole('button').textContent, id).toMatch(words)
    }
  })

  test('the facts name the reset, what is in flight, an amount that is too low and a count that began late', () => {
    const facts = text(<BudgetFacts rule={{ ...rule('bud_betaweek'), reserved: 1_000_000, unpriced_attempts: 3, counted_since: '2026-12-01T16:00:00.000Z', cycle_start: '2026-11-30T16:00:00.000Z' }} settings={admin} audience="admin" />)
    expect(facts).toMatch(/重置在途 ¥6\.66.*金额偏低：3 次尝试没有参考价12-0\d \d\d:00 起计$/)
    expect(text(<BudgetFacts rule={mine('bud_mineold0')} settings={member} audience="member" />)).toContain('不会自动重置')
    const soon = (cycle: 'day' | 'month') => text(<BudgetFacts rule={{ ...rule('all-month'), cycle, cycle_end: '2026-12-19T16:00:00.000Z' }} settings={admin} audience="admin" />)
    expect(soon('day')).toMatch(/^周. \d\d:00 重置/)
    expect(soon('month')).toMatch(/^12-\d\d \d\d:00 重置/)
  })
})

test('behind a budget stand its amounts, then each note it needs once, and a page may keep to the notes it has not said', async () => {
  const open = (of: AnyBudget, more: Partial<Parameters<typeof BudgetPeek>[0]> = {}, caps = TEAM_ADMIN_CAPABILITIES) =>
    behind(<BudgetPeek rule={of} settings={admin} {...more}>x</BudgetPeek>, caps)
  const TIMING = '已用按每次尝试结束的时刻计入周期，调用统计按调用开始的时刻筛选，两处的数不同'
  const tokens = open(rule('bud_alltoken'))
  expect([tokens[0], tokens[2], tokens[6], tokens.length]).toEqual(['已用', '上限', TIMING, 8])
  expect(tokens[4]).toMatch(/输入 ×1、输出 ×4/)
  const money = open({ ...rule('all-month'), used: 1_000_000, cap: 2_000_000, estimated: 1 }, { plan: true })
  expect(money.slice(0, 5)).toEqual(['已用', '≈ ¥6.66', '上限', '¥13.32', TIMING])
  expect(money.slice(6).map((note) => note.slice(0, 6))).toEqual(['按 1 US', '按官方价估算', '套餐账号按官', '由欧洲央行欧'])
  expect(open(rule('bud_alltoken'), { topics: ['timing'] }).slice(4)).toEqual([TIMING])
  const alone = open(rule('bud_alltoken'), {}, withoutLedger(TEAM_ADMIN_CAPABILITIES))
  expect(alone).toHaveLength(6)
  expect(alone.slice(4).join()).toMatch(/^标准 token 按权重.*每天、每周、每月的额度按/)
})

test('the models of a budget: those it covers, none, those an administrator keeps to a count, and the aliases it misses', () => {
  expect(text(<BudgetModels rule={rule('bud_betaglms')} />)).toMatch(/^命中 1 个模型glm-5\.3没有覆盖这些别名：claude-sonnet-5-5/)
  expect(text(<BudgetModels rule={rule('bud_evalnone')} />)).toBe('没有命中任何模型')
  expect(text(<BudgetModels rule={mine('bud_linregex')} />)).toBe('由管理员指定的 1 个模型claude-sonnet-5-5')
  const catalog = { models: ['glm-5.3', 'opus', 'claude-opus-5-5'], aliases: [{ alias: 'opus', model: 'claude-opus-5-5' }] }
  expect(text(<PatternPreview pattern="Claude-*" catalog={catalog} />)).toMatch(/^命中 1 个模型claude-opus-5-5没有覆盖这些别名：opus/)
  expect(text(<PatternPreview pattern="re:(" catalog={catalog} />)).toBe('这个写法在保存时由网关核对')
})

describe('what the form sends', () => {
  test.each([
    ['list_cost', '1,234.5', 1_234_500_000],
    ['list_cost', '0.000001', 1],
    ['list_cost', '0.0000001', 'moneyBad'],
    ['list_cost', '9007199254.740991', Number.MAX_SAFE_INTEGER],
    ['list_cost', '9007199254.740992', 'capLarge'],
    ['tokens', '5,000,000', 5_000_000],
    ['list_cost', '19,99', 'moneyBad'],
    ['list_cost', '0,5', 'moneyBad'],
    ['list_cost', '0,500', 'moneyBad'],
    ['requests', '1,5', 'countBad'],
    ['requests', '1 5', 'countBad'],
    ['requests', '1.5', 'countBad'],
    ['requests', '-1', 'countBad'],
    ['requests', ' ', 'capMissing'],
  ] as const)('a cap of %s written %s is %s', (metric, written, cap) => {
    expect(capOf(written, metric)).toBe(cap)
    if (typeof cap === 'number') expect(capOf(capText(cap, metric), metric)).toBe(cap)
  })

  test('each scope sends its own target and nothing left over from another', () => {
    const draft = { ...draftOf({ kind: 'user_project', project: 'beta', user: 'usr_lin', key: 'key_lin_ci' }, 'requests'), cap: '7', note: ' n ' }
    const limits = { metric: 'requests', cap: 7, cycle: 'month', enforce: true, note: 'n' }
    expect(bodyOf(draft)).toEqual({ ...limits, project: 'beta', user_id: 'usr_lin' })
    expect(bodyOf({ ...draft, kind: 'global' })).toEqual(limits)
    expect(bodyOf({ ...draft, kind: 'key', cycle: 'hours', limited: true, pattern: ' glm-* ' })).toEqual({ ...limits, cycle: 'hours', cycle_hours: 5, model_pattern: 'glm-*', key_id: 'key_lin_ci' })
    expect(myBodyOf({ ...draft, kind: 'key' })).toEqual({ ...limits, key_id: 'key_lin_ci' })
  })

  test('what is missing or out of bounds is named, and an edit sends only what changed', () => {
    const draft = draftOf({ kind: 'user_project', project: 'beta', pattern: '' }, 'tokens')
    expect(problemsOf({ ...draft, cycle: 'hours', hours: '169', note: '额'.repeat(67) }, 'create')).toEqual({ target: 'targetMissing', pattern: 'patternMissing', cap: 'capMissing', hours: 'hoursBad', note: 'noteLong' })
    const old = rule('bud_betaweek')
    expect(problemsOf(editOf(old), 'edit')).toEqual({})
    expect(changesOf(editOf(old), old)).toEqual({})
    expect(changesOf({ ...editOf(old), cap: '5', enforce: !old.enforce }, old)).toEqual({ cap: 5_000_000, enforce: !old.enforce })
  })
})

describe('the form and the confirmations', () => {
  const serve = (over: Partial<AdminApi>) => injectBackend({ ...backend, ...world(), ...over })
  const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })
  const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })

  test('a member sets a budget on a key of their own: the models covered show at once, and a cap of 0 says what it does', async () => {
    const createMyBudget = vi.fn<AdminApi['createMyBudget']>((body) => world().createMyBudget(body))
    serve({ createMyBudget })
    const onDone = vi.fn()
    show(<BudgetForm audience="member" settings={{ ...member, currency: null }} start={{ kind: 'key', key: 'key_lin_ci' }} targets={null} catalog={{ models: ['glm-5.3', 'qwen3-max'] }} onDone={onDone} onCancel={() => {}} />)
    expect(screen.queryByLabelText('作用于')).toBeNull()
    expect(screen.getByRole<HTMLOptionElement>('option', { name: '参考花费' }).disabled).toBe(true)
    fireEvent.click(screen.getByRole('radio', { name: '指定模型' }))
    type('模型写法', 'glm-*')
    expect(screen.getByText('命中 1 个模型')).toBeTruthy()
    expect(button('新建').disabled).toBe(true)
    type('上限', '0')
    expect(screen.getByText('0 会拒绝全部命中的调用')).toBeTruthy()
    fireEvent.click(button('新建'))
    await waitFor(() => expect(onDone).toHaveBeenCalledOnce())
    expect(createMyBudget).toHaveBeenCalledWith({ key_id: 'key_lin_ci', model_pattern: 'glm-*', metric: 'tokens', cap: 0, cycle: 'month', enforce: true, note: '' })
  })

  test('an administrator lowering a budget of a member is told both effects, and a refusal keeps what was written', async () => {
    serve({ updateBudget: async () => Promise.reject({ code: 'not_found', status: 404 }) })
    const own = { ...rule('bud_minemain'), used: 2_000_000, metric: 'requests' as const, cap: 3_000_000, cap_currency: null }
    show(<BudgetForm audience="admin" settings={admin} rule={own} onDone={() => expect.unreachable()} onCancel={() => {}} />)
    expect(screen.getByText('成员可以把它改回去。要固定上限，请另建一条')).toBeTruthy()
    expect(button('保存').disabled).toBe(true)
    type('上限', '5')
    expect(screen.getByText('已达到或低于已用的 2,000,000 次，命中的新调用会立即被拒绝')).toBeTruthy()
    fireEvent.click(button('保存'))
    expect((await screen.findByText('这条额度或它的作用对象已经不在了，请刷新后再试')).closest('[role="alert"]')).toBeTruthy()
    expect(screen.getByLabelText<HTMLInputElement>('上限').value).toBe('5')
  })

  test('money is written, previewed and compared in the currency of the cap, whatever the lists show', () => {
    const form = (of: Budget | null) => {
      cleanup()
      const target = of ? { rule: of } : { start: { kind: 'global' } as const, targets: null, catalog: null }
      return show(<BudgetForm {...target} audience="admin" settings={{ ...admin, currency: 'USD', display_currency: 'CNY', display_rate: '7' }} onDone={() => {}} onCancel={() => {}} />).textContent
    }
    const affix = () => screen.getByLabelText('上限').parentElement?.querySelector('.input__affix')?.textContent
    expect(form(null)).toContain('按记账币种 USD 填写；列表按 ¥ 折算显示')
    expect(affix()).toBe('USD')
    type('上限', '100')
    fireEvent.click(screen.getByRole('button', { name: '≈ ¥700.00' }))
    expect(screen.getByRole('dialog').querySelector('a')?.getAttribute('href')).toBe(ECB_RATES_URL)
    fireEvent.click(screen.getByRole('button', { name: '≈ ¥700.00' }))
    type('上限', '19,99')
    expect(screen.queryByText(/^≈/)).toBeNull()

    form({ ...rule('bud_betaweek'), used: 30_300_000, cap: 33_300_000 })
    expect(affix()).toBe('USD')
    type('上限', '30.3')
    expect(screen.getByText(/^已达到或低于已用的 US\$30\.30，/)).toBeTruthy()
    expect(screen.getByText('≈ ¥212.10')).toBeTruthy()

    expect(form({ ...rule('bud_betaweek'), used: 2_000_000, cap_currency: 'EUR' })).not.toContain('折算')
    type('上限', '1')
    expect(affix()).toBe('EUR')
    expect(screen.getByText(/^已达到或低于已用的 €2\.00，/)).toBeTruthy()
  })

  test('a cap that somebody else changed while the form is open is not written back', async () => {
    const updateBudget = vi.fn<AdminApi['updateBudget']>((body) => world().updateBudget(body))
    serve({ updateBudget })
    const old = { ...rule('bud_betaweek'), cap: 33_300_000 }
    const form = (of: Budget) => (
      <QueryClientProvider client={new QueryClient()}>
        <BudgetForm audience="admin" settings={admin} rule={of} onDone={() => {}} onCancel={() => {}} />
      </QueryClientProvider>
    )
    const { rerender } = render(form(old))
    rerender(form({ ...old, cap: 1_000_000 }))
    expect(button('保存').disabled).toBe(true)
    type('备注', '改过')
    fireEvent.click(button('保存'))
    await waitFor(() => expect(updateBudget).toHaveBeenCalledWith({ id: 'bud_betaweek', note: '改过' }))
  })

  test.each([
    ['reset', 'member', 'resetMyBudget', '清零', /已满的额度随即放行新调用.*不能撤销/],
    ['delete', 'admin', 'deleteBudget', '删除', /也不再限制命中的调用/],
  ] as const)('a %s by the %s says its effect first, and an answer that never came is not called a failure', async (act, audience, method, label, warn) => {
    const run = vi.fn(async () => Promise.reject({ code: 'network_error', status: 0 }))
    serve({ [method]: run })
    show(<BudgetConfirm act={act} audience={audience} target={{ id: 'bud_minemain' }} name="甲" onClose={() => expect.unreachable()} />)
    const dialog = screen.getByRole('alertdialog')
    expect(dialog.textContent).toMatch(warn)
    expect(run).not.toHaveBeenCalled()
    fireEvent.click(button(label))
    await waitFor(() => expect(dialog.textContent).toContain('没有收到结果'))
    expect(run).toHaveBeenCalledWith({ id: 'bud_minemain' })
  })
})

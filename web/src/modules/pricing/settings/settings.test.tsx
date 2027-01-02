import i18n from 'i18next'
import '../../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import { SINGLE_ADMIN_CAPABILITIES, type Capabilities, type Pricing, type PriceOverride } from '../../../data/contract'
import { createWorld, type WorldScript } from '../../../mock/contract/world'
import { asked, comeBack, leaveApp, main, mountApp, queries, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'
import { draftFrom, emptyDraft, isSaved, MOST_TIERS, readDraft, type AmountsDraft } from './draft'
import { unpricedModels } from './unpriced'
import { pricingYaml } from './yaml'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  await i18n.changeLanguage('zh-CN')
})

const READER = withPricing(SINGLE_ADMIN_CAPABILITIES)
const ADMIN: Capabilities = { ...READER, permissions: [...READER.permissions, 'pricing.manage'] }
type Script = Pick<WorldScript, 'pricing' | 'rate'>
const prices = async (over: Partial<Pricing> = {}, script: Script = {}) => {
  const answer = { ...(await createWorld({ pricing: 'on', ...script }).pricing()), ...over }
  await mountApp('/settings?section=pricing', { pricing: async () => answer }, ADMIN, script)
  await settled()
  await waitFor(() => expect(main().querySelector('#pricing-table')).not.toBeNull())
}
const panel = (id: string) => main().querySelector(`#pricing-${id}`) as HTMLElement
const fact = (id: string, label: string) => [...panel(id).querySelectorAll('.set-row')].find((r) => r.querySelector('dt')?.textContent === label)?.querySelector('dd') as HTMLElement
const credits = () => [...main().querySelectorAll<HTMLAnchorElement>(`a[href="${ECB_RATES_URL}"]`)]
const cells = (row: HTMLElement) => [...row.querySelectorAll('td')].map((td) => td.textContent)
const rowOf = (text: string) => within(panel('table')).getAllByText(text)[0]?.closest('tr') as HTMLElement

const WRITES = ['setPriceOverride', 'deletePriceOverride'] as const
const live = async (path = '/settings?section=pricing', { over = {}, caps = ADMIN, script = { pricing: 'unpriced' } }: { over?: Partial<AdminApi>; caps?: Capabilities; script?: Script } = {}) => {
  const world = createWorld({ pricing: 'on', ...script })
  await mountApp(path, { pricing: world.pricing, setPriceOverride: world.setPriceOverride, deletePriceOverride: world.deletePriceOverride, ...over }, caps)
  await settled()
  await waitFor(() => expect(main().querySelector('#pricing-table')).not.toBeNull())
  return world
}
const table = () => within(panel('table'))
const names = () => [...panel('table').querySelectorAll('.price-model > .mono')].map((e) => e.textContent)
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }))
const pick = (name: string | RegExp, at: HTMLElement = main()) => fireEvent.click(within(at).getByRole('radio', { name }))
const sheet = () => document.querySelector('.price-sheet') as HTMLElement
const field = (label: string) => within(sheet()).getByLabelText(label) as HTMLInputElement
const fill = (values: Record<string, string>) => Object.entries(values).forEach(([label, value]) => fireEvent.change(field(label), { target: { value } }))
const save = (name = '保存并立即生效') => within(sheet()).getByRole('button', { name }) as HTMLButtonElement
const sent = () => WRITES.map((name) => queries(name))
const said = () => within(main()).getByRole('status').textContent
const SAVED = { input: 2_000_000, output: 8_000_000, cache_read: 400_000, cache_write: 2_000_000 }

test('a model counts as unpriced by the accounts without a price, merging case spellings into one key', () => {
  const price = { input: 0, output: 0, cache_read: 0, cache_write: 0, cache_write_1h: 0, tiers: [] }
  const on = (account: string, own: typeof price | null) => ({ account, price: own, price_source: own && ('account_model' as const), price_origin: own && ('config' as const), discovered: false })
  const merged = unpricedModels([
    { upstream_model: 'free', list_price: null, list_price_source: null, list_price_origin: null, accounts: [on('a', price)] },
    { upstream_model: 'GLM-5', list_price: price, list_price_source: 'catalog', list_price_origin: null, accounts: [on('a', price), on('b', null)] },
    { upstream_model: 'glm-5', list_price: null, list_price_source: null, list_price_origin: null, accounts: [on('a', null), on('b', null)] },
  ])
  expect(merged).toEqual([{ model: 'GLM-5', accounts: ['a', 'b'] }])
})

test('the export writes each price as it was saved, to the last digit, and leaves out what is not in force', () => {
  const own = (account: string | null, upstream_model: string | null, over: Partial<PriceOverride>): PriceOverride => ({ account, upstream_model, price: null, price_rate: null, revision: 1, updated_at: '2026-12-31T00:00:00.000Z', problem: null, ...over })
  const price = { currency: 'CNY', input: 14_000_000, output: 1, cache_read: 1_234_567, cache_write: 0, cache_write_1h: 0, tiers: [] }
  const fields = (indent: string, values: readonly string[]) => ['input', 'output', 'cache_read', 'cache_write', 'cache_write_1h'].map((f, i) => `${indent}${f}: ${values[i]}`)
  const text = pricingYaml([
    own('b', null, { price_rate: '0.8' }),
    own('b', '*', { price: { ...price, tiers: [{ above: 200_000, input: 2, output: 3, cache_read: 4, cache_write: 5, cache_write_1h: 6 }] } }),
    own(null, 'org/m:1', { price }),
    own(null, 'eur', { price: { ...price, currency: 'EUR' }, problem: 'not_convertible' }),
  ])
  const numbers = ['14', '0.000001', '1.234567', '0', '0']
  expect(text?.split('\n')).toEqual([
    'plugins:', '  - id: pricing', '    config:', '      models:', '        "org/m:1":', '          currency: CNY', ...fields('          ', numbers),
    '      accounts:', '        b:', '          price_rate: 0.8', '          models:', '            "*":', '              currency: CNY', ...fields('              ', numbers),
    '              tiers:', '                - above: 200000', ...fields('                  ', ['0.000002', '0.000003', '0.000004', '0.000005', '0.000006']),
  ])
  expect(pricingYaml([])).toBeNull()
})

test('a draft is a price only when every required amount is written and its tiers ascend, sixteen at most', () => {
  const amounts = { input: '2', output: '8', cache_read: null, cache_write: null, cache_write_1h: null }
  const draft = { ...emptyDraft('CNY'), amounts }
  const full = { currency: 'CNY', input: 2_000_000, output: 8_000_000, cache_read: 2_000_000, cache_write: 2_000_000 }
  const tier = (id: number, above: string) => ({ id, above, amounts })
  expect([MOST_TIERS, readDraft(draft, 'million', 'm').price, readDraft({ ...draft, amounts: { ...amounts, output: '' } }, 'million', 'm').price]).toEqual([16, full, null])
  expect(readDraft({ ...draft, tiers: [tier(1, '100'), tier(2, '200')] }, 'million', 'm').price?.tiers?.map((t) => t.above)).toEqual([100, 200])
  const wrong = readDraft({ ...draft, tiers: [tier(1, '200'), tier(2, '200'), tier(3, '0'), tier(4, '1.5')] }, 'million', 'm')
  expect([wrong.price, wrong.tiers.map((t) => t.above)]).toEqual([null, [null, 'aboveOrder', 'aboveBad', 'aboveBad']])
})

test('a claude model keeps its cache for an hour at twice the input, which has to fit the most a price may be', () => {
  const read = (amounts: Partial<AmountsDraft>, model = 'Claude-Sonnet-5-5', tier: Partial<AmountsDraft> = {}) => {
    const full = { input: '1', output: '1', cache_read: null, cache_write: null, cache_write_1h: null }
    const { price, amounts: base, tiers } = readDraft({ ...emptyDraft('USD'), amounts: { ...full, ...amounts }, tiers: [{ id: 1, above: '200000', amounts: { ...full, ...tier } }] }, 'million', model)
    return [price !== null, base, tiers[0]?.amounts]
  }
  expect(read({ input: '500000' })).toEqual([true, {}, {}])
  expect(read({ input: '500000.000001' })).toEqual([false, { input: 'hourLarge' }, {}])
  expect(read({}, undefined, { input: '600000' })).toEqual([false, {}, { input: 'hourLarge' }])
  for (const fine of [read({ input: '600000', cache_write_1h: '3' }), read({ input: '600000', cache_write: '0' }), read({ input: '600000' }, 'glm-5.3')]) expect(fine).toEqual([true, {}, {}])
  const saved = { currency: 'USD', input: 3, output: 1, cache_read: 1, cache_write: 1, tiers: [] }
  expect([6, 7].map((cache_write_1h) => draftFrom({ ...saved, cache_write_1h }, 'million', 'claude-x').amounts.cache_write_1h)).toEqual([null, '0.000007'])
  expect([6, 1].map((cache_write_1h) => isSaved({ ...saved, cache_write_1h }, { ...saved, tiers: undefined }, 'claude-x'))).toEqual([true, false])
})

describe('the pricing section of the settings', () => {
  test('without pricing there is no such section and nothing asks for prices', async () => {
    await mountApp('/settings?section=pricing')
    await settled()
    expect(within(main()).queryByRole('link', { name: '价格' })).toBeNull()
    expect(asked.pricing).toBeUndefined()
  })

  test('the link from what needs attention and a press on the filter give one list, which a later choice leaves', async () => {
    const bare = { upstream_model: 'bare', list_price: null, list_price_source: null, list_price_origin: null }
    const mine = { account: 'acct-a', price: { ...SAVED, cache_write_1h: 0, tiers: [] }, price_source: 'account_model' as const, price_origin: 'config' as const, discovered: false }
    const answer = await createWorld({ pricing: 'unpriced' }).pricing()
    const over = { pricing: async () => ({ ...answer, models: [{ ...bare, accounts: [mine] }, ...answer.models] }) }
    await live('/settings?section=pricing#unpriced', { over })
    const linked = names()
    expect(linked).toEqual(['MiniMax-M3', 'qwen3-coder-plus', 'bare'])
    expect(main().querySelector('#unpriced')?.contains(rowOf('bare'))).toBe(true)
    expect(cells(rowOf('MiniMax-M3'))[1]).toBe('未设价格1 个账号没有价格')
    expect(cells(rowOf('bare'))[1]).toBe('没有参考价按金额计的额度仍会拒绝它，请给所有账号设一个价')
    pick(/^官方价/)
    await comeBack()
    await settled()
    expect(names()).toEqual(['claude-sonnet-5-5', 'gpt-5.5-codex'])
    await leaveApp()
    await live('/settings?section=pricing', { over })
    expect(names().slice(0, 3)).toEqual(linked)
    expect(main().querySelector('.price-tools')?.textContent).toContain('全部 7未设价格 3手动覆盖 2官方价 2')
    pick(/^未设价格/)
    expect(names()).toEqual(linked)
    fireEvent.change(screen.getByRole('searchbox', { name: '搜索模型或账号' }), { target: { value: 'ACCT-' } })
    expect(names()).toEqual(['bare'])
    expect(main().textContent).not.toContain('pricing.models')
  })

  test('the table gives list and account prices to the last digit, their tiers, where each comes from and what was discovered', async () => {
    await prices({ display_currency: null, display_rate: null, display_rate_source: null, conversion_rates: [], account_rates: [{ account: 'acct-c', price_rate: '0.8', origin: 'config' }], models: [
      { upstream_model: 'big', list_price: { input: 1_234_567, output: 2_000_000, cache_read: 100, cache_write: 0, cache_write_1h: 5, tiers: [{ above: 200_000, input: 3_000_000, output: 4_000_000, cache_read: 1, cache_write: 2, cache_write_1h: 3 }] }, list_price_source: 'catalog', list_price_origin: null, accounts: [
        { account: 'acct-a', price: { input: 1, output: 2, cache_read: 3, cache_write: 4, cache_write_1h: 5, tiers: [] }, price_source: 'account_model', price_origin: 'config', discovered: true },
        { account: 'acct-b', price: null, price_source: null, price_origin: null, discovered: false },
        { account: 'acct-c', price: { input: 0, output: 0, cache_read: 0, cache_write: 0, cache_write_1h: 0, tiers: [] }, price_source: 'catalog', price_origin: null, discovered: false },
      ] },
    ] })
    expect(cells(rowOf('big')).slice(0, 6)).toEqual(['big3 个账号', '未设价格1 个账号没有价格', '1.234567', '2.00', '0.0001', '0.00'])
    expect(table().queryByText('acct-a')).toBeNull()
    expect(screen.queryByRole('radio', { name: /CNY/ })).toBeNull()
    fireEvent.click(table().getByRole('button', { name: /^big/, expanded: false }))
    expect(cells(rowOf('big'))[5]).toBe('0.001 小时 0.000005')
    expect(cells(rowOf('输入与缓存超过 200,000 token 时')).slice(2, 4)).toEqual(['3.00', '4.00'])
    expect(cells(rowOf('acct-a')).slice(0, 6)).toEqual(['acct-a自动发现', '配置文件只用于该账号的这个模型', '0.000001', '0.000002', '0.000003', '0.0000041 小时 0.000005'])
    expect(cells(rowOf('acct-b')).slice(0, 6)).toEqual(['acct-b', '未设价格', '—', '—', '—', '—'])
    expect(cells(rowOf('acct-c'))[1]).toBe('免费 · 官方目录 × 0.8')
    pick('/ 1K')
    expect(cells(rowOf('acct-a'))[2]).toBe('0.000000001')
    expect(panel('table').textContent).toContain('USD，每千 token')
  })

  test('the currency is chosen for the whole table, and a price saved in it is shown as it was saved', async () => {
    const world = createWorld({ pricing: 'on' })
    await world.setPriceOverride({ upstream_model: 'glm-5.3', price: { currency: 'CNY', ...SAVED, input: 1_234_567 }, expected_revision: null })
    await world.setPriceOverride({ account: 'glm-main', upstream_model: '*', price: { currency: 'CNY', ...SAVED }, expected_revision: null })
    await world.setPriceOverride({ upstream_model: 'not-served', price: { currency: 'USD', ...SAVED }, expected_revision: null })
    await live(undefined, { over: { pricing: world.pricing } })
    expect(cells(rowOf('glm-5.3')).slice(1, 4)).toEqual(['网页设置2 个账号按自己的价格', '1.234567', '8.00'])
    expect(cells(rowOf('gpt-5.5-codex')).slice(1, 3)).toEqual(['官方目录', '8.1918'])
    pick(/USD/)
    expect(cells(rowOf('glm-5.3'))[2]).toBe('0.18537')
    expect(cells(rowOf('gpt-5.5-codex'))[2]).toBe('1.23')
    expect(names().at(-1)).toBe('not-served')
    pick(/^手动覆盖/)
    expect(cells(rowOf('not-served')).slice(1, 3)).toEqual(['网页设置没有账号在用', '2.00'])
    expect(cells(rowOf('全部模型'))[0]).toBe('glm-main全部模型')
  })

  test('free writes zeros at once for all accounts, one press or two, and undo takes it back in place', async () => {
    await live('/settings?section=pricing#unpriced')
    press('设为免费 MiniMax-M3')
    press('设为免费 MiniMax-M3')
    await waitFor(() => expect(cells(rowOf('MiniMax-M3')).slice(1, 4)).toEqual(['免费 · 网页设置', '0.00', '0.00']))
    expect(sent()).toEqual([[{ upstream_model: 'MiniMax-M3', price: { currency: 'USD', input: 0, output: 0, cache_read: 0, cache_write: 0 }, expected_revision: null }], []])
    expect(said()).toBe('MiniMax-M3：已设为免费，之后开始的调用不计花费')
    expect(names()).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
    press('撤销 MiniMax-M3')
    await waitFor(() => expect(cells(rowOf('MiniMax-M3'))[1]).toContain('未设价格'))
    expect(queries('deletePriceOverride')).toEqual([{ upstream_model: 'MiniMax-M3', expected_revision: 1 }])
    expect(said()).toBe('MiniMax-M3：已撤销刚才的改动')
  })

  test('the second click of a double press lands where undo now is, and undoes nothing', async () => {
    await live('/settings?section=pricing#unpriced')
    fireEvent.click(screen.getByRole('button', { name: '设为免费 MiniMax-M3' }), { detail: 1 })
    const undo = await screen.findByRole('button', { name: '撤销 MiniMax-M3' })
    fireEvent.click(undo, { detail: 2 })
    await settled()
    expect([cells(rowOf('MiniMax-M3'))[1], sent().map((all) => all.length)]).toEqual(['免费 · 网页设置', [1, 0]])
    fireEvent.click(undo, { detail: 1 })
    await waitFor(() => expect(cells(rowOf('MiniMax-M3'))[1]).toContain('未设价格'))
    expect(sent().map((all) => all.length)).toEqual([1, 1])
  })

  test('the filters part everything in the table: each line is in the whole and in one of them', async () => {
    const world = await live()
    await world.setPriceOverride({ account: 'glm-main', price_rate: '0.5', expected_revision: null })
    await world.setPriceOverride({ account: 'glm-main', upstream_model: '*', price: { currency: 'USD', ...SAVED }, expected_revision: null })
    await world.setPriceOverride({ upstream_model: 'not-served', price: { currency: 'USD', ...SAVED }, expected_revision: null })
    await comeBack()
    await waitFor(() => expect(names()).toContain('not-served'))
    const lines = () => [...panel('table').querySelectorAll('tbody tr')].map((tr) => tr.querySelector('td')?.textContent ?? '')
    const counts = [...main().querySelectorAll('.price-tools [role="radio"]')].map((e) => [e.textContent?.replace(/ ?\d+$/, ''), Number(/\d+$/.exec(e.textContent ?? '')?.[0])] as const)
    const whole = lines()
    const parts = counts.slice(1, 4).map(([name, n]) => {
      pick(new RegExp(`^${name}`))
      expect(lines(), name).toHaveLength(n)
      return lines()
    })
    expect(counts[0]).toEqual(['全部', whole.length])
    expect(parts.flat().sort()).toEqual([...whole].sort())
  })

  test('restoring the default says what applies then, sends the revision that was seen, and can be undone', async () => {
    const world = await live()
    await world.setPriceOverride({ upstream_model: 'glm-5.3', price: { currency: 'CNY', ...SAVED }, expected_revision: null })
    await world.setPriceOverride({ account: 'glm-main', upstream_model: 'glm-5.3', price: { currency: 'CNY', ...SAVED }, expected_revision: null })
    await comeBack()
    await waitFor(() => expect(cells(rowOf('glm-5.3'))[1]).toContain('网页设置'))
    fireEvent.click(table().getByRole('button', { name: /^glm-5.3/, expanded: false }))
    expect(panel('table').textContent).not.toContain('恢复后用')
    fireEvent.focus(screen.getByRole('button', { name: '恢复默认 glm-5.3' }))
    expect((await screen.findByRole('tooltip')).textContent).toBe('恢复后用配置文件或官方目录的价；都没有就回到未设价格')
    press('恢复默认 glm-5.3')
    await waitFor(() => expect(cells(rowOf('glm-5.3'))[1]).toContain('官方目录'))
    expect(said()).toBe('glm-5.3：已恢复默认价格')
    expect(queries('deletePriceOverride')).toEqual([{ upstream_model: 'glm-5.3', expected_revision: 1 }])
    press('撤销 glm-5.3')
    await waitFor(() => expect(cells(rowOf('glm-5.3'))[1]).toContain('网页设置'))
    expect(queries('setPriceOverride').at(-1)).toEqual({ upstream_model: 'glm-5.3', price: { currency: 'CNY', ...SAVED, cache_write_1h: 2_000_000 }, expected_revision: null })
  })

  test('a price is sent in the currency it was typed in, whole, with the cache prices it shows', async () => {
    await live('/settings?section=pricing#unpriced')
    press('设价格 qwen3-coder-plus')
    expect(sheet().textContent).toContain('成员能从参考花费推算出这个价格；协议价请选“仅此账号的该模型”')
    expect(save().disabled).toBe(true)
    fill({ 输入: '14' })
    expect([field('缓存读取').value, field('缓存写入').value]).toEqual(['14', '14'])
    expect(sheet().textContent).toContain('约 $2.1021')
    fill({ 输出: '0.1234567' })
    expect([save().disabled, field('输出').closest('.field')?.querySelector('[role="alert"]')?.textContent]).toEqual([true, '最多 6 位小数'])
    fill({ 输出: '0.123456', 缓存读取: '1.5', 缓存写入: '' })
    fireEvent.blur(field('缓存写入'))
    pick('每千 token', sheet())
    expect(['输入', '输出', '缓存读取', '缓存写入'].map((l) => field(l).value)).toEqual(['0.014', '0.000123456', '0.0015', '0.014'])
    fireEvent.click(save())
    fireEvent.click(save())
    await waitFor(() => expect(sheet()).toBeNull())
    expect(sent()).toEqual([[{ upstream_model: 'qwen3-coder-plus', price: { currency: 'CNY', input: 14_000_000, output: 123_456, cache_read: 1_500_000, cache_write: 14_000_000 }, expected_revision: null }], []])
    expect(said()).toBe('qwen3-coder-plus：已保存，之后开始的调用按新设置计算')
    await waitFor(() => expect(names()).toEqual(['MiniMax-M3']))
  })

  test('one account, or all its models, is priced apart, with a one-hour price and tiers when asked for', async () => {
    const world = await live()
    press('设价格 glm-5.3')
    pick('仅此账号的该模型', sheet())
    fireEvent.change(field('账号'), { target: { value: 'glm-spare' } })
    expect(sheet().textContent).toContain('现在的价格 · 配置文件')
    fill({ 输入: '2', 输出: '8', '1 小时缓存写入': '4' })
    fireEvent.click(within(sheet()).getByRole('button', { name: '加一档' }))
    const tier = within(within(sheet()).getByRole('group', { name: '第 1 档' }))
    for (const [label, value] of [['超过多少 token', '200,000'], ['输入', '3'], ['输出', '9']] as const) fireEvent.change(tier.getByLabelText(label), { target: { value } })
    fireEvent.click(save())
    await waitFor(() => expect(sheet()).toBeNull())
    const three = { input: 3_000_000, cache_read: 3_000_000, cache_write: 3_000_000 }
    expect(queries('setPriceOverride')).toEqual([{ account: 'glm-spare', upstream_model: 'glm-5.3', price: { currency: 'CNY', input: 2_000_000, output: 8_000_000, cache_read: 2_000_000, cache_write: 2_000_000, cache_write_1h: 4_000_000, tiers: [{ above: 200_000, output: 9_000_000, ...three }] }, expected_revision: null }])
    press('设价格 glm-5.3')
    pick('该账号下全部模型', sheet())
    fill({ 输入: '1', 输出: '1' })
    fireEvent.click(save())
    await waitFor(() => expect(sheet()).toBeNull())
    expect((await world.pricing()).overrides?.map((o) => [o.account, o.upstream_model])).toEqual([['glm-main', '*'], ['glm-spare', 'glm-5.3']])
  })

  test('a price someone else saved first is shown beside what was typed, which is kept, and is overwritten only on purpose', async () => {
    const world = await live()
    press('设价格 glm-5.3')
    fill({ 输入: '3', 输出: '9' })
    await world.setPriceOverride({ upstream_model: 'GLM-5.3', price: { currency: 'USD', ...SAVED }, expected_revision: null })
    fireEvent.click(save())
    await waitFor(() => expect(sheet().textContent).toContain('这个价格刚被别人改过，你填的内容还在'))
    expect(sheet().querySelector('.price-moved')?.textContent).toContain('对方保存的输入$2.00输出$8.00缓存读取$0.40缓存写入$2.00')
    expect([field('输入').value, field('输出').value]).toEqual(['3', '9'])
    expect(await world.pricing().then((p) => p.overrides?.[0]?.price?.input)).toBe(2_000_000)
    fireEvent.click(save('覆盖并保存'))
    await waitFor(() => expect(sheet()).toBeNull())
    expect(queries('setPriceOverride').map((b) => b.expected_revision)).toEqual([null, 1])
    expect((await world.pricing()).overrides?.map((o) => [o.price?.currency, o.price?.input])).toEqual([['CNY', 3_000_000]])
  })

  test('a save the gateway did not confirm is not repeated blindly: what is saved now is compared with what was typed', async () => {
    const world = createWorld({ pricing: 'unpriced' })
    const lost: AdminApi['setPriceOverride'] = async (body) => world.setPriceOverride(body).then(() => Promise.reject({ code: 'network_error', status: 0 }))
    await live(undefined, { over: { pricing: world.pricing, setPriceOverride: lost } })
    press('设价格 MiniMax-M3')
    fill({ 输入: '3', 输出: '9' })
    fireEvent.click(save())
    await waitFor(() => expect(sheet().textContent).toContain('现在保存的和你填的一样，不用再保存'))
    expect(sheet().textContent).toContain('网关没有确认是否已生效')
    expect(within(sheet()).queryByRole('button', { name: /保存/ })).toBeNull()
    fireEvent.click(within(sheet()).getByRole('button', { name: '完成' }))
    expect([sheet(), queries('setPriceOverride').length]).toEqual([null, 1])
  })

  test('an account gets a multiplier of the official price, checked before it is sent, and loses it again', async () => {
    await live()
    fireEvent.click(table().getByRole('button', { name: /^gpt-5.5-codex/, expanded: false }))
    const account = panel('table').querySelector('.price-line .id-link')?.textContent as string
    press(/^设倍率/)
    fill({ 倍率: '0.1234' })
    expect([save().disabled, sheet().textContent]).toEqual([true, expect.stringContaining('0 到 1000，最多 3 位小数')])
    fill({ 倍率: '0.80' })
    fireEvent.click(save())
    await waitFor(() => expect(cells(rowOf(account))[1]).toBe('官方目录 × 0.8'))
    press(/^倍率 × 0.8/)
    fireEvent.click(within(sheet()).getByRole('button', { name: '恢复默认' }))
    await waitFor(() => expect(cells(rowOf(account))[1]).toBe('官方目录'))
    expect(sent()).toEqual([[{ account, price_rate: '0.8', expected_revision: null }], [{ account, expected_revision: 1 }]])
  })

  test.each([
    ['may not manage prices', {}, READER],
    ['uses a plugin that takes no settings', { overrides: null }, ADMIN],
  ] as const)('who %s sees the prices and the export but no way to write', async (_, answer, caps) => {
    const world = createWorld({ pricing: 'unpriced' })
    await live('/settings?section=pricing#unpriced', { caps, over: { pricing: async () => ({ ...(await world.pricing()), ...answer }) } })
    pick(/^全部/)
    for (const b of table().getAllByRole('button', { expanded: false })) fireEvent.click(b)
    expect(table().getAllByRole('button').every((b) => b.hasAttribute('aria-expanded'))).toBe(true)
    expect(panel('table').querySelector('.price-do')).toBeNull()
    expect(screen.getByText('导出 YAML').closest('details')?.open).toBe(false)
    expect(sent()).toEqual([[], []])
  })

  test('the sources, the stale catalog, the failed fetches, the spend log and the accounts that do not exist are all told', async () => {
    await prices({ unmatched_accounts: ['gone-a', 'gone-b'], cost_log: { storage: 'memory', write_errors: 3, dropped: 0, last_error_at: null } }, { rate: 'builtin' })
    expect(within(main()).getAllByRole('alert').map((e) => e.textContent)).toEqual(['价格设置里写了现在不存在的账号：gone-a、gone-b。核对账号 ID，或删掉这几项。', '官方价目录可能已过时，厂商改过的价格不一定已经反映进来。'])
    expect([fact('catalog', '官方价来自').textContent, fact('catalog', '当前这份').textContent]).toEqual(['models.dev', '内置快照'])
    for (const [id, label] of [['catalog', '抓取时刻'], ['catalog', '上次拉取失败'], ['money', '上次拉取失败']] as const) expect(fact(id, label).textContent, label).toMatch(/\d\d:\d\d$/)
    expect([fact('money', '记账币种').textContent, fact('money', '显示币种').textContent]).toEqual(['USD', 'CNY'])
    expect(['保存方式', '写入失败', '丢弃的记录', '上次写入失败'].map((l) => fact('log', l).textContent)).toEqual(['不保存流水', '3', '0', '没有'])
    expect(panel('money').textContent).toContain('汇率可能已过时')
    await leaveApp()
    await prices()
    expect(within(main()).queryAllByRole('alert')).toHaveLength(0)
  })

  const used = (...sources: Pricing['conversion_rates'][number]['rate_source'][]) => sources.map((rate_source, i) => ({ currency: ['EUR', 'JPY'][i] as string, rate: '0.9', rate_source, rate_at: rate_source === 'config' ? null : '2026-12-29T00:00:00.000Z' }))
  test.each([
    ['live', undefined, 1],
    ['builtin', undefined, 1],
    ['config', undefined, 0],
    ['config', used('config', 'live'), 1],
    ['none', used('builtin'), 1],
    ['none', used('config'), 0],
    ['none', [], 0],
  ] as const)('a %s display rate with %j behind the prices: the central bank is credited %i times', async (rate, conversions, links) => {
    await prices(conversions ? { conversion_rates: [...conversions] } : {}, { rate })
    expect(credits()).toHaveLength(links)
    for (const a of credits()) expect([a.target, a.rel, a.closest('details,[hidden]'), a.parentElement?.textContent]).toEqual(['_blank', 'noopener noreferrer', null, '由欧洲央行欧元参考汇率换算为美元基准'])
    if (links === 0) expect(main().textContent).not.toContain('欧洲央行')
    if (rate === 'config') expect(fact('money', '显示用的汇率').textContent).toBe('1 USD = 7 CNY配置里写定')
  })

  test('each rate gives the day the central bank published it, also west of Greenwich', async () => {
    vi.stubEnv('TZ', 'America/New_York')
    await prices({ display_rate_at: '2026-12-29T00:00:00.000Z', conversion_rates: used('live', 'config') })
    expect(fact('money', '显示用的汇率').textContent).toBe('1 USD = 6.66 CNY在线取得更新于 2026 年 12 月 29 日')
    expect(fact('money', '价格表用到的汇率').textContent).toBe('1 USD = 0.9 EUR在线取得更新于 2026 年 12 月 29 日1 USD = 0.9 JPY配置里写定')
  })

  test('prices that cannot be read say so, in English too', async () => {
    await i18n.changeLanguage('en')
    await mountApp('/settings?section=pricing', { pricing: () => Promise.reject({ code: 'pricing_unavailable', status: 503 }) }, ADMIN)
    await waitFor(() => expect(main().textContent).toContain('Pricing is off; enable the pricing plugin in the config and reload'))
    expect(panel('table')).toBeNull()
  })

  test('the plan note stays on settings when accounts or presets cannot be read', async () => {
    const answer = await createWorld({ pricing: 'on' }).pricing()
    await mountApp('/settings?section=pricing', { pricing: async () => answer, presets: () => Promise.reject({ code: 'internal_error', status: 500 }) }, ADMIN)
    await settled()
    await waitFor(() => expect(panel('money').textContent).toContain('套餐账号按官方 API 价折算'))
  })
})

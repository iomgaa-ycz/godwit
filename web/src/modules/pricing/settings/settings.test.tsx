import i18n from 'i18next'
import '../../../i18n'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { SINGLE_ADMIN_CAPABILITIES, type Pricing } from '../../../data/contract'
import { createWorld, type WorldScript } from '../../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'
import { accountsSnippet, modelsSnippet, unpricedModels } from './unpriced'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  await i18n.changeLanguage('zh-CN')
})

const ADMIN = withPricing(SINGLE_ADMIN_CAPABILITIES)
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
const rowOf = (text: string) => within(panel('table')).getByText(text).closest('tr') as HTMLElement

const BARE = [{ model: 'm:1', accounts: ['b'] }, { model: 'm2', accounts: ['a', 'b'] }]
const FILL = (indent: string) => ['input', 'output', 'cache_read', 'cache_write'].map((f) => `${indent}${f}: PRICE`)

describe('the lines to copy into config.yaml', () => {
  test('global prices go under models and negotiated ones under each account, with every required price left to fill in', () => {
    const head = ['plugins:', '  - id: pricing', '    config:']
    expect(modelsSnippet(BARE).split('\n')).toEqual([...head, '      models:', '        "m:1":', ...FILL('          '), '        m2:', ...FILL('          ')])
    expect(accountsSnippet(BARE).split('\n')).toEqual([
      ...head, '      accounts:',
      '        a:', '          models:', '            m2:', ...FILL('              '),
      '        b:', '          models:', '            "m:1":', ...FILL('              '), '            m2:', ...FILL('              '),
    ])
  })

  test('a model counts as unpriced by the accounts without a price, merging case spellings into one key', () => {
    const price = { input: 0, output: 0, cache_read: 0, cache_write: 0, cache_write_1h: 0, tiers: [] }
    const on = (account: string, own: typeof price | null) => ({ account, price: own, price_source: own && ('account_model' as const), price_origin: own && ('config' as const), discovered: false })
    const merged = unpricedModels([
      { upstream_model: 'free', list_price: null, list_price_source: null, list_price_origin: null, accounts: [on('a', price)] },
      { upstream_model: 'GLM-5', list_price: price, list_price_source: 'catalog', list_price_origin: null, accounts: [on('a', price), on('b', null)] },
      { upstream_model: 'glm-5', list_price: null, list_price_source: null, list_price_origin: null, accounts: [on('a', null), on('b', null)] },
    ])
    expect(merged).toEqual([{ model: 'GLM-5', accounts: ['a', 'b'] }])
    expect(modelsSnippet(merged).match(/glm-5/gi)).toEqual(['GLM-5'])
  })
})

describe('the pricing section of the settings', () => {
  test('without pricing there is no such section and nothing asks for prices', async () => {
    await mountApp('/settings?section=pricing')
    await settled()
    expect(within(main()).queryByRole('link', { name: '价格' })).toBeNull()
    expect(asked.pricing).toBeUndefined()
  })

  test('models without a price are listed with their accounts, and their lines can be copied', async () => {
    await prices({}, { pricing: 'unpriced' })
    expect([...panel('unpriced').querySelectorAll('.price-bare li > .mono')].map((e) => e.textContent)).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
    const copied: string[] = []
    Object.defineProperty(document, 'execCommand', { configurable: true, value: () => copied.push((document.querySelector('body > textarea') as HTMLTextAreaElement).value) > 0 })
    for (const name of ['复制全局价配置', '复制协议价配置']) fireEvent.click(screen.getByRole('button', { name }))
    await waitFor(() => expect(copied).toHaveLength(2))
    expect(copied).toEqual([...panel('unpriced').querySelectorAll('pre')].map((e) => e.textContent))
    expect(copied[0]).toContain('      models:\n        MiniMax-M3:\n          input: PRICE')
    expect(copied[1]).toContain('      accounts:\n')
  })

  test('the table gives list and account prices to the last digit, their tiers, where each comes from and what was discovered', async () => {
    await prices({ models: [
      { upstream_model: 'big', list_price: { input: 1_234_567, output: 2_000_000, cache_read: 100, cache_write: 0, cache_write_1h: 5, tiers: [{ above: 200_000, input: 3_000_000, output: 4_000_000, cache_read: 1, cache_write: 2, cache_write_1h: 3 }] }, list_price_source: 'catalog', list_price_origin: null, accounts: [
        { account: 'acct-a', price: { input: 1, output: 2, cache_read: 3, cache_write: 4, cache_write_1h: 5, tiers: [] }, price_source: 'account_model', price_origin: 'config', discovered: true },
        { account: 'acct-b', price: null, price_source: null, price_origin: null, discovered: false },
      ] },
    ] })
    expect(cells(rowOf('big'))).toEqual(['big2 个账号', '1 个账号没有价格', '1.234567', '2.00', '0.0001', '0.00', '0.000005'])
    expect(cells(rowOf('输入与缓存超过 200,000 token 时')).slice(2, 4)).toEqual(['3.00', '4.00'])
    expect(rowOf('big').querySelectorAll('td.num')).toHaveLength(5)
    expect(within(panel('table')).queryByText('acct-a')).toBeNull()
    fireEvent.click(within(panel('table')).getByRole('button', { name: /big/, expanded: false }))
    expect(cells(rowOf('acct-a'))).toEqual(['acct-a自动发现', '该账号对此模型的配置价', '0.000001', '0.000002', '0.000003', '0.000004', '0.000005'])
    expect(cells(rowOf('acct-b'))).toEqual(['acct-b', '没有价格', '—', '—', '—', '—', '—'])
  })

  test('the sources, the stale catalog, the failed fetches, the spend log and the accounts that do not exist are all told', async () => {
    await prices({ unmatched_accounts: ['gone-a', 'gone-b'], cost_log: { storage: 'memory', write_errors: 3, dropped: 0, last_error_at: null } }, { rate: 'builtin' })
    expect(within(main()).getAllByRole('alert').map((e) => e.textContent)).toEqual(['价格配置里写了现在不存在的账号：gone-a、gone-b。核对账号 ID，或删掉这几项。', '官方价目录可能已过时，厂商改过的价格不一定已经反映进来。'])
    expect([fact('catalog', '官方价来自').textContent, fact('catalog', '当前这份').textContent]).toEqual(['models.dev', '内置快照'])
    for (const [id, label] of [['catalog', '抓取时刻'], ['catalog', '上次拉取失败'], ['money', '上次拉取失败']] as const) expect(fact(id, label).textContent, label).toMatch(/\d\d:\d\d$/)
    expect([fact('money', '记账币种').textContent, fact('money', '显示币种').textContent]).toEqual(['USD', 'CNY'])
    expect(['保存方式', '写入失败', '丢弃的记录', '上次写入失败'].map((l) => fact('log', l).textContent)).toEqual(['不保存流水', '3', '0', '没有'])
    expect(panel('money').textContent).toContain('汇率可能已过时')
    await leaveApp()
    await prices()
    expect(within(main()).queryAllByRole('alert')).toHaveLength(0)
    expect(panel('unpriced')).toBeNull()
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

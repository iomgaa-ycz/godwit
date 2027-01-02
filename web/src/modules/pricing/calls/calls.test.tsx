import '../../../i18n'
import i18n from 'i18next'
import { fireEvent, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import { SINGLE_ADMIN_CAPABILITIES } from '../../../data/contract'
import { PRICED_CALLS } from '../../../mock/contract/pricing'
import { createWorld } from '../../../mock/contract/world'
import { asked, leaveApp, main, mountApp, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'
import { exactForAttempts } from '../shared/amount'
import { sameAmount } from './parts'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  await leaveApp()
  await i18n.changeLanguage('zh-CN')
})

const ADMIN = withPricing(SINGLE_ADMIN_CAPABILITIES)
const PLAN = '套餐账号按官方 API 价折算，不是套餐实付'
const held = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  return document.querySelector('.figcard') as HTMLElement
}
const attribution = (of: HTMLElement) => [...of.querySelectorAll('a')].filter((a) => a.getAttribute('href') === ECB_RATES_URL)
const head = () => main().querySelector('thead th:last-child')
const total = () => held(main().querySelector('.desc__item .figure'))
const priced = createWorld({ pricing: 'on' })
const mountCall = async (id: string, change: object = {}, over: Partial<AdminApi> = {}) => {
  await mountApp(`/calls/${id}`, { call: async () => ({ ...(await priced.call(id)), ...change }), ...over }, ADMIN)
  await settled()
}
const facts = (): Record<string, string | null> => {
  const panel = [...main().querySelectorAll('section.panel')].find((p) => ['花费', 'Spend'].includes(p.querySelector('h2')?.textContent ?? ''))
  return Object.fromEntries([...(panel?.querySelectorAll('.desc__item') ?? [])].map((i) => [i.querySelector('dt')?.textContent ?? '', i.querySelector('dd')?.textContent ?? null]))
}
const attempts = (): string[][] => {
  for (const b of main().querySelectorAll('.calls-tl__toggle[aria-expanded="false"]')) fireEvent.click(b)
  return [...main().querySelectorAll('.calls-tl dl:not(.calls-kv)')].map((dl) => [...dl.children].map((d) => [...d.children].map((e) => e.textContent).join(' ')))
}

describe('the spend column of the call list', () => {
  test('every state has its own words, right-aligned, and none of them is a zero or free', async () => {
    await mountApp('/calls', {}, ADMIN)
    await settled()
    expect([...main().querySelectorAll('thead th')].at(-1)?.textContent).toBe('花费')
    const cell = (id: string) => main().querySelector(`tbody a[href*="/calls/${id}?"]`)?.closest('tr')?.lastElementChild
    expect([PRICED_CALLS.cacheHit, PRICED_CALLS.directKey, PRICED_CALLS.recordMissing, PRICED_CALLS.unpriced].map((id) => cell(id)?.textContent)).toEqual(['缓存命中，不计费', '自带 key，不计费', '没有可用记录', '没有价格'])
    expect(cell(PRICED_CALLS.partlyUnpriced)?.textContent).toMatch(/^至少 ¥\d+\.\d{4}$/)
    const cells = [...main().querySelectorAll('tbody tr td:last-child')]
    expect(cells.every((c) => c.classList.contains('num'))).toBe(true)
    expect(cells.map((c) => c.textContent)).toContain('没有用量')
    expect(cells.some((c) => c.querySelector('.tnum')?.textContent?.startsWith('¥'))).toBe(true)
    expect(main().textContent).not.toMatch(/免费|¥0\.0000/)
  })

  test('a call in flight has no amount', async () => {
    await mountApp('/calls?result=running', {}, ADMIN)
    await settled()
    const cells = [...main().querySelectorAll('tbody tr td:last-child')].map((c) => c.textContent)
    expect(new Set(cells)).toEqual(new Set(['—']))
  })

  test.each([['live', 1], ['builtin', 1], ['config', 0], ['none', 0]] as const)('a %s rate has %i links to the central bank behind the head of the column, and nothing is said under the list', async (rate, links) => {
    await mountApp('/calls', {}, ADMIN, { rate })
    await settled()
    const card = held(head()?.querySelector('.figure'))
    await waitFor(() => expect(card.textContent).toContain(PLAN))
    expect(card.textContent).toMatch(/^花费.*金额为估算/)
    expect(attribution(card).map((a) => [a.textContent, a.target, a.rel])).toEqual(Array(links).fill(['由欧洲央行欧元参考汇率换算', '_blank', 'noopener noreferrer']))
    expect(main().querySelectorAll('.figure')).toHaveLength(1)
    expect(main().textContent).not.toMatch(/汇率|估算|欧洲央行/)
  })

  test.each(['/calls', '/calls/refused', '/projects/alpha?tab=calls'])('on a phone the card of %s opens from the second line of the merged head, and no row has one', async (path) => {
    vi.stubGlobal('matchMedia', (media: string) => ({ matches: /max-width: (767|1199)px/.test(media), media, addEventListener() {}, removeEventListener() {} }))
    await mountApp(path, {}, ADMIN, { rate: 'live' })
    await settled()
    const table = head()?.closest('table')
    expect(table?.querySelectorAll('thead th')).toHaveLength(2)
    expect(head()?.textContent).toBe('用量 · 入 → 出花费')
    expect(table?.querySelectorAll('.figure')).toHaveLength(1)
    expect(attribution(held(head()?.querySelector('.figure')))).toHaveLength(1)
  })

  test('with pricing off there is no column, no note and no question about prices', async () => {
    await mountApp('/calls')
    await settled()
    expect([...main().querySelectorAll('thead th')].map((h) => h.textContent)).not.toContain('花费')
    expect(main().querySelector('.figure')).toBeNull()
    expect(asked.pricing).toBeUndefined()
  })
})

describe('the spend of one call', () => {
  test('a partly priced call gives lower bounds, its status, its price version and the notes', async () => {
    await mountCall(PRICED_CALLS.partlyUnpriced)
    const shown = facts()
    for (const label of ['合计', '参考花费', '失败尝试的花费']) expect(shown[label], label).toMatch(/^至少 ¥/)
    expect(shown).toMatchObject({ 挡下的失败的花费: '¥0.0000', 计价: '有尝试没有价格', 价格版本: 'feed0000beef' })
    const card = total()
    await waitFor(() => expect(card.textContent).toContain(PLAN))
    expect(attribution(card)).toHaveLength(1)
    expect(main().textContent).not.toMatch(/汇率|估算|欧洲央行/)
  })

  test('a priced call can lack a list price, and a failure without a price is not a zero', async () => {
    await mountCall(PRICED_CALLS.listUnpriced)
    expect(facts()).toMatchObject({ 合计: expect.stringMatching(/^¥/), 参考花费: '没有价格', 计价: '有价格' })
    await leaveApp()
    await mountCall(PRICED_CALLS.failureUnpriced)
    expect(facts()).toMatchObject({ 合计: expect.stringMatching(/^至少 ¥/), 失败尝试的花费: '没有价格', 挡下的失败的花费: '没有价格' })
  })

  test.each([
    [PRICED_CALLS.cacheHit, {}, '缓存命中，不计费', '不计费'],
    [PRICED_CALLS.directKey, {}, '自带 key，不计费', '不计费'],
    [PRICED_CALLS.recordMissing, {}, '没有可用记录', '没有可用记录'],
    ['100003', { pricing_status: 'no_usage', cost_micros: 0, list_cost_micros: 0, price_version: null }, '没有用量', '没有用量'],
  ])('call %s without amounts says why once', async (id, change, spend, status) => {
    await mountCall(id, change)
    expect(facts()).toEqual({ 合计: spend, 计价: status, 价格版本: '—' })
    expect(main().querySelector('.desc__item .figure')).toBeNull()
  })

  test('a call in flight has no spend section', async () => {
    await mountCall('100003', { ended_at: null, pricing_status: null, cost_micros: null })
    expect(facts()).toEqual({})
    expect(attempts()).toEqual([])
  })

  test('the plan note is for calls that used a plan account, and stays when that cannot be told', async () => {
    const onlyOn = async (account: string, over?: Partial<AdminApi>) => {
      const call = await priced.call(PRICED_CALLS.partlyUnpriced)
      await mountCall(call.id, { account, attempt_records: call.attempt_records?.map((r) => ({ ...r, account })) }, over)
    }
    await onlyOn('deepseek-a')
    await waitFor(() => expect(asked.presets).toBeDefined())
    expect(total().textContent).not.toContain(PLAN)
    await leaveApp()
    await onlyOn('deepseek-a', { accounts: () => Promise.reject({ code: 'internal_error', status: 500 }) })
    const card = total()
    await waitFor(() => expect(card.textContent).toContain(PLAN))
  })
})

describe('the spend of each attempt', () => {
  test('an attempt with a price, one without and one without usage are told apart', async () => {
    await mountCall(PRICED_CALLS.partlyUnpriced)
    const shown = attempts()
    expect(shown[0]).toEqual([expect.stringMatching(/^花费 ¥/), '价格来源 官方目录价'])
    expect(shown.slice(1)).toEqual([['花费 没有价格'], ['花费 没有用量'], ['花费 没有用量'], ['花费 没有用量']])
  })

  test.each([
    ['account_model', '该账号对此模型的配置价'],
    ['account_default', '该账号的统一配置价'],
    ['model_default', '此模型的配置价'],
    ['catalog', '官方目录价'],
    ['highest_known', '其他账号对此模型的最高配置价'],
  ] as const)('a price from %s is named, with the list amount when it differs', async (price_source, words) => {
    const call = await priced.call('100003')
    const usage = { input_tokens: { value: 10, unit: 'token', source: 'measured' as const } }
    const record = { ...call.attempt_records?.at(-1), usage, cost_micros: 1_000_000, list_cost_micros: 2_000_000, price_source }
    await mountCall('100003', { pricing_status: 'priced', list_unpriced: false, attempt_records: [record] })
    expect(attempts()).toEqual([['花费 ¥6.6600', '参考花费 ¥13.3200', `价格来源 ${words}`]])
  })

  test('the section and the attempts have English words too', async () => {
    await i18n.changeLanguage('en')
    await mountCall(PRICED_CALLS.partlyUnpriced)
    expect(Object.keys(facts())).toEqual(['Total', 'List-price spend', 'Spend on failed attempts', 'Spend on failures caught', 'Pricing', 'Price version'])
    expect(attempts()[0]?.at(-1)).toBe('Price source Official list price')
  })
})

test('a part without attempts or with one priced attempt is exact, and amounts are compared by value and by word', () => {
  const least = { kind: 'known', micros: 0, atLeast: true } as const
  const one = { kind: 'known', micros: 5, atLeast: true } as const
  expect(exactForAttempts(least, 0)).toEqual({ ...least, atLeast: false })
  expect(exactForAttempts(least, 1)).toBe(least)
  expect(exactForAttempts(one, 1)).toEqual({ ...one, atLeast: false })
  expect(exactForAttempts(one, 2)).toBe(one)
  expect(exactForAttempts({ kind: 'word', word: 'unpriced' }, 0)).toEqual({ kind: 'word', word: 'unpriced' })
  expect([sameAmount(least, { ...least }), sameAmount(least, { ...least, micros: 1 }), sameAmount(null, least)]).toEqual([true, false, false])
  expect(sameAmount({ kind: 'word', word: 'unpriced' }, { kind: 'word', word: 'noUsage' })).toBe(false)
})

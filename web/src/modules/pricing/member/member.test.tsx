import '../../../i18n'
import { act, fireEvent, waitFor } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { AdminApi } from '../../../data/api'
import type { MyCallRow } from '../../../data/contract'
import { createWorld } from '../../../mock/contract/world'
import { asked, leaveApp, main, MEMBER_CAPABILITIES, mountApp, queries, settled, withPricing } from '../../../mock/harness'
import { ECB_RATES_URL } from '../../../components/money/RateNote'

vi.setConfig({ testTimeout: 30_000 })
afterEach(async () => {
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  await leaveApp()
  await act(async () => void (await i18n.changeLanguage('zh-CN')))
})

const MEMBER = withPricing(MEMBER_CAPABILITIES)
const DISCLAIMER = '按官方价估算，不是账单'
const world = () => createWorld({ me: MEMBER.actor?.id, pricing: 'on', rate: 'live' })
const open = async (path: string, over: Partial<AdminApi> = {}, script: Parameters<typeof mountApp>[3] = {}) => {
  await mountApp(path, over, MEMBER, script)
  await settled()
}
const behind = (trigger: Element | null | undefined): HTMLElement => {
  fireEvent.click(trigger as Element)
  const card = document.querySelector('.figcard')?.cloneNode(true) as HTMLElement
  fireEvent.click(trigger as Element)
  return card
}
const AT = '.my-sums .figure, .my-kpi .figure, thead .figure, .summary .figure'
const card = () => behind(main().querySelector(AT))
const priced = async (): Promise<MyCallRow> => {
  const row = (await world().myCalls({ period: '7d', limit: 100 })).rows.find((r) => r.ended_at !== null && r.list_unpriced === false && (r.list_cost_micros ?? 0) > 0)
  if (!row) throw new Error('no priced call in the development world')
  return row
}

const USED: MyCallRow['usage'] = { input_tokens: { value: 10, unit: 'token', source: 'measured' } }
const SETTLED = { ended_at: '2026-12-16T09:00:00.000Z', cache_hit: false, direct_key: false, list_unpriced: false, list_cost_micros: 1_000_000, usage: USED }
const NOTHING = { list_unpriced: null, list_cost_micros: null, usage: {} }
const STATES: [string, Partial<MyCallRow>, string, string][] = [
  ['in flight, even on a hit with an own key', { ...SETTLED, ...NOTHING, ended_at: null, cache_hit: true, direct_key: true }, '—', '—'],
  ['a cache hit, even with an own key', { ...SETTLED, ...NOTHING, cache_hit: true, direct_key: true }, '缓存命中，不计费', 'Cache hit, not billed'],
  ['an own key, even without a record', { ...SETTLED, ...NOTHING, direct_key: true }, '自带 key，不计费', 'Own key, not billed'],
  ['no record', { ...SETTLED, ...NOTHING }, '没有可用记录', 'No usable record'],
  ['no list price at all', { ...SETTLED, list_unpriced: true, list_cost_micros: null }, '没有价格', 'No price'],
  ['a list price for some attempts', { ...SETTLED, list_unpriced: true }, '至少 ¥6.6600', 'At least CN¥6.6600'],
  ['no usage', { ...SETTLED, list_cost_micros: 0, usage: {} }, '没有用量', 'No usage'],
  ['a known amount', SETTLED, '¥6.6600', 'CN¥6.6600'],
]

describe('what a member reads for a call, by the first condition that holds', () => {
  const list = async () => {
    const base = await priced()
    const answer = await world().myCalls({})
    return { ...answer, total: STATES.length, rows: STATES.map(([, state], i) => ({ ...base, ...state, id: String(900_001 + i) })) }
  }

  test.each([['zh-CN', 2, '参考花费', DISCLAIMER], ['en', 3, 'List-price spend', 'Estimated at official prices, not a bill']] as const)('the list says all eight in %s', async (lang, at, header, disclaimer) => {
    await act(async () => void (await i18n.changeLanguage(lang)))
    const answer = await list()
    await mountApp('/my/calls', { myCalls: async () => answer }, MEMBER)
    await waitFor(() => expect(main().querySelectorAll('tbody tr')).toHaveLength(STATES.length))
    const cells = [...main().querySelectorAll('tbody tr td:last-child')]
    expect(cells.map((c) => c.textContent)).toEqual(STATES.map((s) => s[at]))
    expect(main().querySelector('thead th:last-child')?.textContent).toBe(header)
    expect(cells.filter((c) => c.querySelector('.tone-bad'))).toHaveLength(1)
    expect(card().textContent).toContain(disclaimer)
    expect(main().querySelectorAll('.figure')).toHaveLength(1)
    expect(main().textContent).not.toContain(disclaimer)
    expect(main().textContent).not.toMatch(/免费|\bfree\b/i)
  })

  test.each(STATES)('its own page: %s', async (_, state, words) => {
    const { id } = await priced()
    const call = { ...(await world().myCall(id)), ...state }
    await open(`/my/calls/${id}`, { myCall: async () => call })
    const label = [...main().querySelectorAll('.summary__label')].find((e) => e.textContent === '参考花费')
    expect(label?.nextElementSibling?.textContent).toBe(state.ended_at === null ? undefined : words)
    expect(main().textContent).not.toContain(DISCLAIMER)
    expect(main().querySelector(AT) !== null && card().textContent?.includes(DISCLAIMER)).toBe(words.includes('¥'))
    expect(main().querySelector('.my-tl')?.textContent?.includes('参考花费')).toBe(state.list_unpriced !== null)
  })
})

describe('the sums of a member', () => {
  const total = { list_cost_micros: 2_000_000, list_unpriced_calls: 2, cost_missing_calls: 1, usage: USED }
  const stats = (over: Partial<typeof total> | { list_cost_micros: null } = {}): Partial<AdminApi> => ({
    myCallsStats: async (q) => {
      const answer = await world().myCallsStats(q)
      return { ...answer, total: { ...answer.total, ...total, ...over } }
    },
  })
  const gaps = () => [...card().querySelectorAll('a[href^="/admin"]')].map((a) => [a.textContent, a.getAttribute('href')])

  test.each([
    ['/my', '.my-sums', '7 天参考花费至少 ¥13.32', 'period=7d'],
    ['/my/projects/beta', '.my-kpis', '参考花费至少 ¥13.32', 'project=beta'],
  ])('%s gives a lower bound, and each gap opens the calls behind it', async (path, box, words, scope) => {
    await open(path, stats())
    await waitFor(() => expect(main().querySelector(box)?.textContent).toContain(words))
    expect(gaps()).toEqual([
      ['2 个调用没有参考价', `/admin/my/calls?${scope}&list_unpriced=1`],
      ['另有 1 个调用没有可用记录，不在合计内', `/admin/my/calls?${scope}&cost_missing=1`],
    ])
    expect(card().textContent).toContain(DISCLAIMER)
    expect(main().querySelector(box)?.textContent).not.toMatch(/个调用没有|不是账单/)
  })

  test.each(['/my', '/my/projects/beta'])('%s says a sum with no gap plainly, and a sum without a price in words', async (path) => {
    await open(path, stats({ list_unpriced_calls: 0, cost_missing_calls: 0 }))
    await waitFor(() => expect(main().textContent).toContain('参考花费¥13.32'))
    expect(gaps()).toEqual([])
    await leaveApp()
    await open(path, stats({ list_cost_micros: null }))
    await waitFor(() => expect(main().textContent).toContain('参考花费没有价格'))
    expect(gaps()).toHaveLength(2)
  })
})

describe('the rate beside a member’s amounts', () => {
  const pages = async () => ['/my', '/my/projects/beta', '/my/calls', `/my/calls/${(await priced()).id}`]

  test.each([
    ['live', [DISCLAIMER, '汇率更新于 2026 年 12 月 16 日', '由欧洲央行欧元参考汇率换算为美元基准'], true],
    ['builtin', [DISCLAIMER, '汇率更新于 2026 年 11 月 7 日', '汇率可能已过时', '由欧洲央行欧元参考汇率换算为美元基准'], true],
    ['config', [DISCLAIMER, '按配置的固定汇率折算'], false],
  ] as const)('a %s rate is told behind an amount on every page, with its day in UTC and the link to the central bank only when it comes from there', async (rate, words, linked) => {
    vi.stubEnv('TZ', 'America/New_York')
    for (const path of await pages()) {
      await open(path, {}, { rate })
      await waitFor(() => expect(main().querySelector(AT), path).not.toBeNull())
      const said = card()
      for (const part of words) expect(said.textContent, path).toContain(part)
      expect(said.textContent, path).not.toMatch(/套餐|账号/)
      expect(main().textContent, path).not.toMatch(/汇率|不是账单|欧洲央行/)
      const links = [...said.querySelectorAll<HTMLAnchorElement>(`a[href="${ECB_RATES_URL}"]`)]
      expect(links, path).toHaveLength(linked ? 1 : 0)
      expect(said.textContent?.includes('欧洲央行'), path).toBe(linked)
      for (const a of links) expect([a.target, a.rel], path).toEqual(['_blank', 'noopener noreferrer'])
      await leaveApp()
    }
  })

  test.each(['/my/calls', '/my/projects/beta?tab=calls'])('on a phone the card of %s opens from the second line of the merged head', async (path) => {
    vi.stubGlobal('matchMedia', (media: string) => ({ matches: /max-width: (767|1199)px/.test(media), media, addEventListener() {}, removeEventListener() {} }))
    await open(path, {}, { rate: 'live' })
    const head = main().querySelector('thead th:last-child')
    expect(head?.textContent).toBe('用量 · 入 → 出参考花费')
    expect(behind(head?.querySelector('.figure')).querySelectorAll(`a[href="${ECB_RATES_URL}"]`)).toHaveLength(1)
  })

  test('only the routes of the member are asked, and never about what a call really cost', async () => {
    for (const path of await pages()) {
      await open(path)
      expect(asked.myCalls ?? asked.myCallsStats ?? asked.myCall, path).toBeDefined()
      expect(Object.keys(asked).filter((k) => k !== 'capabilities' && !k.startsWith('my')), path).toEqual([])
      for (const q of [...queries('myCalls'), ...queries('myCallsStats')]) {
        expect(q, path).not.toHaveProperty('pricing_status')
        expect(q.sort_by, path).not.toBe('cost')
      }
      await leaveApp()
    }
  })

  test('with pricing off no page says anything of money', async () => {
    for (const path of await pages()) {
      await mountApp(path, {}, MEMBER_CAPABILITIES)
      await settled()
      expect(main().textContent, path).not.toMatch(/花费|¥|汇率|不是账单/)
      await leaveApp()
    }
  })
})

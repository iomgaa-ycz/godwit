import '../../../i18n'
import i18n from 'i18next'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { NS_MONEY } from '../../../components/money/i18n'
import { ECB_RATES_URL, rateDay, RateAttribution, RateNote } from '../../../components/money/RateNote'
import type { CallRow, RateFields } from '../../../data'
import { attemptListSpend, attemptSpend, callListSpend, callSpend, totalListSpend, totalSpend, type Amount } from './amount'
import { NS_PRICING } from './i18n'
import { priceProblem } from './problem'
import { Spend, SpendCell, SpendGaps } from './Spend'
import { SpendPeek } from './SpendPeek'

vi.mock('../../../components/ui/app-link', async () => {
  const { hrefOf } = await import('../../../lib/links')
  return { AppLinkTo: ({ link, children, ...rest }: { link: Parameters<typeof hrefOf>[0]; children: ReactNode }) => <a href={hrefOf(link)} {...rest}>{children}</a> }
})

afterEach(async () => {
  cleanup()
  vi.unstubAllEnvs()
  vi.unstubAllGlobals()
  await i18n.changeLanguage('zh-CN')
})

const OFF: RateFields = { currency: null, display_currency: null, display_rate: null, display_rate_source: null, display_rate_at: null, display_rate_stale: null }
const PLAIN: RateFields = { ...OFF, currency: 'USD' }
const LIVE: RateFields = { currency: 'USD', display_currency: 'CNY', display_rate: '6.68', display_rate_source: 'live', display_rate_at: '2026-12-29T00:00:00.000Z', display_rate_stale: false }
const USED = { input_tokens: { value: 10, unit: 'token', source: 'measured' } } as const
const CALL = {
  ended_at: '2026-12-17T00:00:00.000Z',
  cache_hit: false,
  direct_key: false,
  usage: USED,
  pricing_status: 'priced',
  cost_micros: 1_500_000,
  list_cost_micros: 2_000_000,
  failed_cost_micros: 0,
  blocked_cost_micros: 0,
  list_unpriced: false,
} satisfies Partial<CallRow>
const known = (micros: number, atLeast = false): Amount => ({ kind: 'known', micros, atLeast })
const word = (w: string) => ({ kind: 'word', word: w })
const said = (amount: Amount | null, rates = LIVE, precision?: 'call' | 'headline'): string => {
  const { container, unmount } = render(<Spend amount={amount} rates={rates} precision={precision} />)
  const text = container.textContent ?? ''
  unmount()
  return text
}

describe('what a call cost', () => {
  test('the actual amount follows the pricing status, and a missing one is a word, never a zero', () => {
    expect(callSpend(CALL)).toEqual(known(1_500_000))
    expect(callSpend(CALL, 'failed_cost_micros')).toEqual(known(0))
    expect(callSpend({ ...CALL, ended_at: null, pricing_status: null, cost_micros: null })).toBeNull()
    expect(callSpend({ ...CALL, pricing_status: null, cost_micros: null })).toEqual(word('noRecord'))
    expect(callSpend({ ...CALL, pricing_status: 'exempt', cache_hit: true, cost_micros: null })).toEqual(word('cacheHit'))
    expect(callSpend({ ...CALL, pricing_status: 'exempt', cost_micros: null })).toEqual(word('directKey'))
    expect(callSpend({ ...CALL, pricing_status: 'no_usage', cost_micros: 0 })).toEqual(word('noUsage'))
    expect(callSpend({ ...CALL, pricing_status: 'unpriced', cost_micros: null })).toEqual(word('unpriced'))
    expect(callSpend({ ...CALL, pricing_status: 'unpriced' })).toEqual(known(1_500_000, true))
  })

  test('the list amount is read in the order a member can read it, whatever the pricing status says', () => {
    const none = { ...CALL, list_cost_micros: null, list_unpriced: null }
    expect(callListSpend(CALL)).toEqual(known(2_000_000))
    expect(callListSpend({ ...none, ended_at: null, cache_hit: true })).toBeNull()
    expect(callListSpend({ ...none, cache_hit: true, direct_key: true })).toEqual(word('cacheHit'))
    expect(callListSpend({ ...none, direct_key: true })).toEqual(word('directKey'))
    expect(callListSpend(none)).toEqual(word('noRecord'))
    expect(callListSpend({ ...none, list_unpriced: true })).toEqual(word('unpriced'))
    expect(callListSpend({ ...CALL, list_unpriced: true })).toEqual(known(2_000_000, true))
    expect(callListSpend({ ...CALL, list_cost_micros: 0, usage: { input_tokens: { value: 0, unit: 'token', source: 'unavailable' } } })).toEqual(word('noUsage'))
    expect(callListSpend({ ...CALL, list_cost_micros: 0 })).toEqual(known(0))
  })

  test('an attempt with no price is told from one with no usage and from a free one', () => {
    expect(attemptSpend(CALL, { cost_micros: 0, price_source: 'catalog' })).toEqual(known(0))
    expect(attemptSpend(CALL, { cost_micros: 0, price_source: null })).toEqual(word('noUsage'))
    expect(attemptSpend({ ...CALL, pricing_status: 'unpriced' }, { cost_micros: null, price_source: null })).toEqual(word('unpriced'))
    expect(attemptSpend({ ...CALL, pricing_status: null }, { cost_micros: null, price_source: null })).toEqual(word('noRecord'))
    expect(attemptListSpend(CALL, { list_cost_micros: null, usage: USED })).toEqual(word('unpriced'))
    expect(attemptListSpend(CALL, { list_cost_micros: 0, usage: {} })).toEqual(word('noUsage'))
    expect(attemptListSpend(CALL, { list_cost_micros: 7, usage: USED })).toEqual(known(7))
  })

  test('a total is a lower bound while some of its calls have no price, and each kind of amount has its own count', () => {
    const total = { cost_micros: 5, failed_cost_micros: 0, blocked_cost_micros: 0, list_cost_micros: 9, unpriced_calls: 1, list_unpriced_calls: 0, cost_missing_calls: 2, usage: USED }
    expect(totalSpend(total)).toEqual(known(5, true))
    expect(totalListSpend(total)).toEqual(known(9))
    expect(totalSpend({ ...total, cost_micros: null })).toEqual(word('unpriced'))
    expect(totalSpend({ ...total, cost_micros: null, unpriced_calls: 0 })).toEqual(word('noRecord'))
    expect(totalSpend({ ...total, cost_micros: null, unpriced_calls: 0, cost_missing_calls: 0 })).toBeNull()
    expect(totalSpend({ ...total, cost_micros: 0, unpriced_calls: 0, usage: {} })).toEqual(word('noUsage'))
  })
})

describe('how an amount is written', () => {
  test('it is converted, rounded to its smallest unit, and says when it is less than that or only a lower bound', () => {
    expect(said(known(1_500_000))).toBe('¥10.02')
    expect(said(known(1_500_000), PLAIN)).toBe('US$1.50')
    expect(said(known(0))).toBe('¥0.00')
    expect(said(known(100))).toBe('少于 ¥0.01')
    expect(said(known(100), LIVE, 'call')).toBe('¥0.0007')
    expect(said(known(1), LIVE, 'call')).toBe('少于 ¥0.0001')
    expect(said(known(290_000, true), PLAIN)).toBe('至少 US$0.29')
    expect(said(known(1_999_999, true), PLAIN)).toBe('至少 US$1.99')
    expect(said(known(100, true), PLAIN)).toBe('至少 US$0.0001')
    expect(said(known(5_000_000), { ...LIVE, display_currency: 'JPY', display_rate: '150.4' })).toBe('JP¥752')
  })

  test('only a headline leaves out the decimals, and only from ten thousand as it is written', () => {
    const headline = [9_999_990_000, 9_999_994_999, 9_999_995_000, 10_000_000_000, 123_663_580_000].map((micros) => said(known(micros), PLAIN, 'headline'))
    expect(headline).toEqual(['US$9,999.99', 'US$9,999.99', 'US$10,000', 'US$10,000', 'US$123,664'])
    expect([said(known(9_999_999_000, true), PLAIN, 'headline'), said(known(12_345_990_000, true), PLAIN, 'headline')]).toEqual(['至少 US$9,999.99', '至少 US$12,345'])
    expect([said(known(123_663_580_000), PLAIN), said(known(0), PLAIN, 'headline')]).toEqual(['US$123,663.58', 'US$0.00'])
  })

  test('beside a leading number the words of a bound stand apart from the amount', () => {
    const { container } = render(<Spend amount={known(290_000, true)} rates={PLAIN} lead />)
    expect(container.querySelector('.spend-lead')?.textContent).toBe('至少 US$0.29')
    expect(container.querySelector('.spend-lead > .spend-bound')?.textContent).toBe('至少')
  })

  test.each([[false, ''], [true, '参考花费 ']])('in a list on a phone: %s, where there is no column head, the amount carries its name', (phone, name) => {
    vi.stubGlobal('matchMedia', () => ({ matches: phone, addEventListener() {}, removeEventListener() {} }))
    expect(render(<SpendCell label="listSpend" amount={known(1_500_000)} rates={PLAIN} />).container.textContent).toBe(`${name}US$1.5000`)
  })

  test('nothing to show is a dash, and only a missing price asks for attention', () => {
    expect([said(null), said(known(1), OFF)]).toEqual(['—', '—'])
    const { container } = render(<><Spend amount={{ kind: 'word', word: 'unpriced' }} rates={LIVE} /><Spend amount={{ kind: 'word', word: 'noUsage' }} rates={LIVE} /><Spend amount={known(9e12)} rates={LIVE} /></>)
    expect([...container.querySelectorAll('.tone-bad')].map((e) => e.textContent)).toEqual(['没有价格'])
    expect(container.querySelector('.tnum')?.textContent).toBe('¥60,120,000.00')
  })

  test.each([['zh-CN', ['没有价格', '没有可用记录', '缓存命中，不计费', '自带 key，不计费', '没有用量']], ['en', ['No price', 'No usable record', 'Cache hit, not billed', 'Own key, not billed', 'No usage']]])('the words of %s', async (lng, words) => {
    await i18n.changeLanguage(lng)
    expect(['unpriced', 'noRecord', 'cacheHit', 'directKey', 'noUsage'].map((w) => said(word(w) as Amount))).toEqual(words)
    expect([NS_PRICING, NS_MONEY].map((ns) => Object.keys(i18n.getResourceBundle(lng, ns)).length)).toEqual([13, 10])
  })

  test('a count of calls without money opens those calls, and a member is never sent to a filter that is not theirs', () => {
    const counts = { unpriced_calls: 2, list_unpriced_calls: 1, cost_missing_calls: 3 }
    const { unmount } = render(<SpendGaps audience="admin" counts={counts} />)
    expect(screen.getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['2 个调用没有价格', '/admin/calls?pricing_status=unpriced'], ['3 个调用没有可用记录，不在合计内', '/admin/calls?cost_missing=1']])
    unmount()
    render(<SpendGaps audience="member" counts={counts} />)
    expect(screen.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/admin/my/calls?list_unpriced=1', '/admin/my/calls?cost_missing=1'])
  })
})

describe('the note beside a converted amount', () => {
  const note = (rates: RateFields, audience: 'admin' | 'member' = 'admin', plan = false) => {
    cleanup()
    return render(<RateNote rates={rates} audience={audience} plan={plan} />).container
  }
  const parts = (el: HTMLElement) => [...(el.querySelector('p')?.children ?? [])].map((e) => e.textContent)
  const ECB = '由欧洲央行欧元参考汇率换算为美元基准'

  test.each([
    ['zh-CN', ['金额为估算', '按 1 USD = 6.68 CNY 折算，汇率更新于 2026 年 12 月 29 日', ECB], '由欧洲央行欧元参考汇率换算'],
    ['en', ['Amounts are estimates', 'Converted at 1 USD = 6.68 CNY, rate updated Dec 29, 2026', 'Derived from European Central Bank euro reference rates, converted to USD base'], 'Derived from European Central Bank euro reference rates'],
  ])('in %s a rate of the central bank says its value, its day, its source and that it was converted, with a link that opens in a window of its own', async (lng, words, linked) => {
    await i18n.changeLanguage(lng)
    for (const display_rate_source of ['live', 'builtin'] as const) {
      const el = note({ ...LIVE, display_rate_source })
      expect(parts(el), display_rate_source).toEqual(words)
      const link = el.querySelector('a') as HTMLAnchorElement
      expect([link.textContent, link.getAttribute('href'), link.target, link.rel, link.closest('details,[hidden]')]).toEqual([linked, ECB_RATES_URL, '_blank', 'noopener noreferrer', null])
    }
  })

  test('an old rate may be out of date; a configured one names no source and has no link', () => {
    expect(parts(note({ ...LIVE, display_rate_source: 'builtin', display_rate_stale: true }, 'member'))).toEqual(['按官方价估算，不是账单', '按 1 USD = 6.68 CNY 折算，汇率更新于 2026 年 12 月 29 日', '汇率可能已过时', ECB])
    const fixed = note({ ...LIVE, display_rate_source: 'config', display_rate_at: null }, 'admin', true)
    expect(parts(fixed)).toEqual(['金额为估算', '套餐账号按官方 API 价折算，不是套餐实付', '按配置的固定汇率折算'])
    expect(fixed.querySelector('a')).toBeNull()
  })

  test.each([['America/New_York', 28], ['America/Los_Angeles', 28], ['Asia/Shanghai', 29], ['Pacific/Kiritimati', 29]])('the day of a rate is the one the bank published, not the one of a browser in %s', (zone, local) => {
    vi.stubEnv('TZ', zone)
    expect(new Date('2026-12-29T00:00:00.000Z').getDate()).toBe(local)
    expect([rateDay('2026-12-29T00:00:00.000Z', 'zh-CN'), rateDay('2026-12-29T00:00:00.000Z', 'en')]).toEqual(['2026 年 12 月 29 日', 'Dec 29, 2026'])
  })

  test('without a conversion only the estimate is said, and without pricing nothing is', () => {
    expect(parts(note(PLAIN))).toEqual(['金额为估算'])
    expect(note(OFF).childNodes).toHaveLength(0)
  })

  test('one rate of the central bank among several is enough to name it, and none names no one', () => {
    render(<><RateAttribution sources={['config', 'builtin']} /><RateAttribution sources={['config', null]} /></>)
    expect(screen.getAllByRole('link')).toHaveLength(1)
  })
})

describe('what stands behind an amount', () => {
  const GAPS = { unpriced_calls: 2, list_unpriced_calls: 5, cost_missing_calls: 3 }
  const open = (rates: RateFields | undefined, more: Partial<Parameters<typeof SpendPeek>[0]> = {}) => {
    cleanup()
    const { container } = render(<SpendPeek title="花费" rates={rates} audience="admin" {...more}>¥10.02</SpendPeek>)
    expect(container.textContent).toBe('¥10.02')
    const trigger = screen.queryByRole('button')
    if (trigger === null) return null
    fireEvent.click(trigger)
    return [...screen.getByRole('dialog').querySelectorAll('strong, dt, dd, li')].map((e) => e.textContent)
  }
  const RATE = '按 1 USD = 6.68 CNY 折算，汇率更新于 2026 年 12 月 29 日'
  const ECB = '由欧洲央行欧元参考汇率换算为美元基准'

  test('the title and the parts come first, then each note once: what is missing, the rate, the estimate, the plan, the bank', () => {
    const rows = [{ name: '总花费', value: '¥10.02' }]
    expect(open(LIVE, { rows, gaps: { counts: GAPS, search: { period: '7d' } }, plan: true })).toEqual(['花费', '总花费', '¥10.02', '2 个调用没有价格', '另有 3 个调用没有可用记录，不在合计内', RATE, '金额为估算', '套餐账号按官方 API 价折算，不是套餐实付', ECB])
    expect(screen.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/admin/calls?period=7d&pricing_status=unpriced', '/admin/calls?period=7d&cost_missing=1', ECB_RATES_URL])
    expect(open({ ...LIVE, display_rate_stale: true }, { audience: 'member', gaps: { counts: GAPS } })).toEqual(['花费', '5 个调用没有参考价', '另有 3 个调用没有可用记录，不在合计内', RATE, '汇率可能已过时', '按官方价估算，不是账单', ECB])
  })

  test('a configured rate names no bank, and with the display currency off the estimate is still explained', () => {
    expect(open({ ...LIVE, display_rate_source: 'config', display_rate_at: null }, { gaps: { counts: {} } })).toEqual(['花费', '按配置的固定汇率折算', '金额为估算'])
    expect(open(PLAIN)).toEqual(['花费', '金额为估算'])
  })

  test('without rates, or without a currency to keep the ledger in, the amount is only text', () => {
    expect([open(undefined), open(OFF)]).toEqual([null, null])
  })
})

test.each(['zh-CN', 'en'])('in %s every reason a price was not saved has words of its own, and an answer that never came is not called a refusal', (lng) => {
  const said = (error: string | null, cls: 'N' | 'U' = 'N') => priceProblem(i18n.getFixedT(lng, NS_PRICING), { pending: false, result: null, failure: null, error, cls })
  const codes = ['price_not_convertible', 'revision_conflict', 'too_many_overrides', 'pricing_unavailable', 'account_not_found', 'not_found', 'bad_request', 'forbidden', 'browser_session_required', 'internal_error']
  const words = [...codes.map((code) => said(code)), said('network_error', 'U')]
  expect(new Set(words).size).toBe(words.length)
  for (const text of words) expect(text).toMatch(/[ \u4e00-\u9fff]/)
  expect(said(null)).toBeNull()
})

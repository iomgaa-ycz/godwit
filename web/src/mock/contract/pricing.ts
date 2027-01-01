import type { AccountRow, CallRow, Price, PriceSource, Pricing, PricingModel, RateFields } from '../../data/contract'
import { addUsage, type AttemptBill, type PricingBook } from './calls'
import { overrideStore, type OverrideStore } from './overrides'
import { at, nine } from './samples'

export type PricingMode = 'off' | 'on' | 'unpriced'
export type RateMode = 'live' | 'builtin' | 'config' | 'none'

const HOUR = 3_600_000
const OLD_VERSION = 'feed0000dead'
const MILLION = 1_000_000

const ecbDay = (offsetMs: number): string => `${at(offsetMs).slice(0, 10)}T00:00:00.000Z`

const NO_RATE: RateFields = { currency: 'USD', display_currency: null, display_rate: null, display_rate_source: null, display_rate_at: null, display_rate_stale: null }
const RATES: Record<RateMode, RateFields> = {
  live: { ...NO_RATE, display_currency: 'CNY', display_rate: '6.66', display_rate_source: 'live', display_rate_at: ecbDay(-24 * HOUR), display_rate_stale: false },
  builtin: { ...NO_RATE, display_currency: 'CNY', display_rate: '6.5', display_rate_source: 'builtin', display_rate_at: ecbDay(-40 * 24 * HOUR), display_rate_stale: true },
  config: { ...NO_RATE, display_currency: 'CNY', display_rate: '7', display_rate_source: 'config', display_rate_at: null, display_rate_stale: false },
  none: NO_RATE,
}

const priceOf = (input: number, output: number): Price => ({ input, output, cache_read: input / 10, cache_write: input, cache_write_1h: input * 2, tiers: [] })
const LIST: Record<string, Price> = {
  'glm-5.3': { ...priceOf(1_110_000, 4_440_000), tiers: [{ above: 111_000, input: 2_220_000, output: 8_880_000, cache_read: 222_000, cache_write: 2_220_000, cache_write_1h: 4_440_000 }] },
  'MiniMax-M3': priceOf(330_000, 1_230_000),
  'deepseek-v4-pro': priceOf(440_000, 1_760_000),
  'gpt-5.5-codex': priceOf(1_230_000, 9_870_000),
  'qwen3-coder-plus': priceOf(550_000, 2_220_000),
  'claude-sonnet-5-5': priceOf(3_210_000, 12_340_000),
}
const WITHOUT_PRICE: ReadonlySet<string> = new Set(['MiniMax-M3', 'qwen3-coder-plus'])
const DEALS: Record<string, { source: PriceSource; percent: number }> = {
  'glm-spare': { source: 'account_model', percent: 50 },
  'deepseek-b': { source: 'account_default', percent: 80 },
  'ds-mixed': { source: 'model_default', percent: 100 },
  'custom-a': { source: 'highest_known', percent: 100 },
}
const dealOf = (account: string | null) => DEALS[account ?? ''] ?? { source: 'catalog' as const, percent: 100 }
const scaled = ({ tiers, ...price }: Price, percent: number): Price => {
  const by = <T extends object>(o: T): T => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, k === 'above' ? v : Math.round((v * percent) / 100)])) as T
  return { ...by(price), tiers: tiers.map(by) }
}

const SAMPLE = { cacheHit: '100011', directKey: '100013', failureUnpriced: '100016', partlyUnpriced: '100017', recordMissing: '100023', unpriced: '100025', listUnpriced: '100031' } as const
export const PRICED_CALLS = SAMPLE

type Usage = CallRow['usage']
const tokens = (usage: Usage, name: string): number | null => {
  const entry = usage[name]
  return entry && entry.source !== 'unavailable' ? entry.value : null
}
const measured = (usage: Usage): boolean => Object.keys(usage).some((name) => tokens(usage, name) !== null)

function micros(usage: Usage, price: Price): number {
  const n = (name: string): number => tokens(usage, name) ?? 0
  const hour = n('cache_write_1h_tokens')
  const total = n('input_tokens') * price.input + n('output_tokens') * price.output + n('cache_read_tokens') * price.cache_read + (n('cache_write_tokens') - hour) * price.cache_write + hour * price.cache_write_1h
  return Math.round(total / MILLION)
}

const FAILED_USAGE: Usage = { input_tokens: { value: 40_000, unit: 'token', source: 'measured' }, output_tokens: { value: 900, unit: 'token', source: 'measured' } }

function usagesOf(row: CallRow): Usage[] {
  const answer = tokens(row.usage, 'cache_write_tokens') ? { ...row.usage, cache_write_1h_tokens: { value: 256, unit: 'token', source: 'measured' as const } } : row.usage
  return Array.from({ length: row.attempts }, (_, i) => (i === row.attempts - 1 ? answer : i < 2 ? FAILED_USAGE : {}))
}

const total = (parts: readonly (number | null)[]): number | null => {
  const known = parts.filter((p) => p !== null)
  return known.length === 0 && parts.length > 0 ? null : known.reduce((a, b) => a + b, 0)
}

export function pricingBook(mode: PricingMode, rate: RateMode): PricingBook | undefined {
  if (mode === 'off') return undefined
  const overrides = overrideStore(RATES[rate])
  const version = overrides.version()
  const listPrice = (model: string | null): Price | null => (model === null || (mode === 'unpriced' && WITHOUT_PRICE.has(model)) ? null : (LIST[model] ?? null))

  const attempts = (row: CallRow): AttemptBill[] =>
    usagesOf(row).map((usage, i) => {
      if (row.ended_at === null || row.id === SAMPLE.cacheHit || row.id === SAMPLE.directKey || row.id === SAMPLE.recordMissing) return { usage, cost_micros: null, list_cost_micros: null, price_source: null }
      if (!measured(usage)) return { usage, cost_micros: 0, list_cost_micros: 0, price_source: null }
      const gone = row.id === SAMPLE.unpriced || (row.id === SAMPLE.failureUnpriced && i === 0) || (row.id === SAMPLE.partlyUnpriced && i === 1)
      const price = gone ? null : listPrice(row.model)
      const deal = dealOf(row.account)
      if (price === null) return { usage, cost_micros: null, list_cost_micros: null, price_source: null }
      const ownPrice = row.id === SAMPLE.listUnpriced
      return { usage, cost_micros: micros(usage, scaled(price, deal.percent)), list_cost_micros: ownPrice ? null : micros(usage, price), price_source: ownPrice ? 'account_model' : deal.source }
    })

  const price = (row: CallRow): CallRow => {
    const bills = attempts(row)
    const next: CallRow = { ...row, usage: addUsage(bills.map((b) => b.usage)), cache_hit: row.id === SAMPLE.cacheHit, direct_key: row.id === SAMPLE.directKey }
    if (row.ended_at === null || row.id === SAMPLE.recordMissing) return next
    if (next.cache_hit || next.direct_key) return { ...next, pricing_status: 'exempt' }
    const billed = bills.filter((b) => measured(b.usage))
    const failed = billed.filter((b) => bills.indexOf(b) < row.failed_attempts)
    const failedCost = failed.length === 0 ? 0 : total(failed.map((b) => b.cost_micros))
    return {
      ...next,
      cost_micros: total(billed.map((b) => b.cost_micros)),
      list_cost_micros: total(billed.map((b) => b.list_cost_micros)),
      failed_cost_micros: failedCost,
      blocked_cost_micros: row.segment === 'recovered' ? failedCost : 0,
      pricing_status: billed.length === 0 ? 'no_usage' : billed.some((b) => b.cost_micros === null) ? 'unpriced' : 'priced',
      list_unpriced: billed.some((b) => b.list_cost_micros === null),
    }
  }

  return {
    rates: RATES[rate],
    price,
    attempts,
    version: (row) => (row.pricing_status !== 'priced' && row.pricing_status !== 'unpriced' ? null : row.id === SAMPLE.unpriced ? OLD_VERSION : version),
    answer: (accounts) => pricingAnswer(accounts, RATES[rate], rate, listPrice, overrides),
    overrides,
  }
}

type Written = Pick<PricingModel['accounts'][number], 'price' | 'price_source' | 'price_origin'>

function priceFor(account: string, model: string, list: Price | null, overrides: OverrideStore): Written {
  const deal = dealOf(account)
  const steps = [
    ['account_model', overrides.price(account, model)],
    ['account_default', overrides.price(account, '*')],
    ['model_default', overrides.price(null, model)],
  ] as const
  for (const [price_source, own] of steps) {
    if (own) return { price: own, price_source, price_origin: 'store' }
    if (list && deal.source === price_source) return { price: scaled(list, deal.percent), price_source, price_origin: 'config' }
  }
  const rate = overrides.rate(account)
  return { price: list && scaled(list, (rate ?? 1) * 100), price_source: list && (rate === null && deal.source === 'highest_known' ? deal.source : 'catalog'), price_origin: null }
}

function pricingAnswer(accounts: readonly AccountRow[], rates: RateFields, rate: RateMode, listPrice: (model: string) => Price | null, overrides: OverrideStore): Pricing {
  const names = [...new Set(accounts.flatMap((a) => a.models))].sort()
  const models = names.map((name): PricingModel => {
    const list = listPrice(name)
    const everywhere = overrides.price(null, name)
    const serving = accounts.filter((a) => a.models.includes(name)).sort((a, b) => (a.id < b.id ? -1 : 1))
    return {
      upstream_model: name,
      list_price: everywhere ?? list,
      list_price_source: everywhere ? 'model_default' : list && 'catalog',
      list_price_origin: everywhere && 'store',
      accounts: serving.map((a) => ({ account: a.id, ...priceFor(a.id, name, list, overrides), discovered: !a.configured_models.includes(name) })),
    }
  })
  const source = rates.display_rate_source
  return {
    snapshot_at: nine(0),
    ...rates,
    currency: 'USD',
    price_version: overrides.version(),
    catalog_version: 'feedfeedfeed',
    catalog_source: rate === 'builtin' ? 'builtin' : 'live',
    catalog_fetched_at: at(rate === 'builtin' ? -40 * 24 * HOUR : -4 * HOUR),
    catalog_stale: rate === 'builtin',
    catalog_last_error_at: rate === 'builtin' ? at(-2 * HOUR) : null,
    fx_last_error_at: rate === 'builtin' ? at(-2 * HOUR) : null,
    conversion_rates: source === null || rates.display_rate === null ? [] : [{ currency: 'CNY', rate: rates.display_rate, rate_source: source, rate_at: rates.display_rate_at }],
    cost_log: { storage: 'file', write_errors: 0, dropped: 0, last_error_at: null },
    models,
    unmatched_accounts: [],
    overrides: overrides.list(),
    account_rates: overrides.rates(),
  }
}

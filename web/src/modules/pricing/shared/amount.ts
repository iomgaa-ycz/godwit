import type { CallAttemptRecord, CallRow, RateFields } from '../../../data'
import { usageView, type UsageMap } from '../../../lib/usage'

export type Unbilled = 'unpriced' | 'noRecord' | 'cacheHit' | 'directKey' | 'noUsage'
export type Amount = { kind: 'known'; micros: number; atLeast: boolean } | { kind: 'word'; word: Unbilled }

const known = (micros: number, atLeast = false): Amount => ({ kind: 'known', micros, atLeast })
const word = (w: Unbilled): Amount => ({ kind: 'word', word: w })

type ListPriced = Pick<CallRow, 'ended_at' | 'cache_hit' | 'direct_key' | 'list_cost_micros' | 'list_unpriced'> & { usage: UsageMap }
type Priced = Pick<CallRow, 'ended_at' | 'cache_hit' | 'pricing_status' | 'cost_micros' | 'failed_cost_micros' | 'blocked_cost_micros'>
export type SpendField = 'cost_micros' | 'failed_cost_micros' | 'blocked_cost_micros'

const unmetered = (usage: UsageMap): boolean => {
  const { total, others } = usageView(usage)
  return total === null && others.length === 0
}

const exemptWord = (call: Pick<CallRow, 'cache_hit'>): Amount => word(call.cache_hit ? 'cacheHit' : 'directKey')

export function callSpend(call: Priced, field: SpendField = 'cost_micros'): Amount | null {
  if (call.ended_at === null) return null
  if (call.pricing_status === null) return word('noRecord')
  if (call.pricing_status === 'exempt') return exemptWord(call)
  if (call.pricing_status === 'no_usage') return word('noUsage')
  const micros = call[field]
  return micros === null ? word('unpriced') : known(micros, call.pricing_status === 'unpriced')
}

export function callListSpend(call: ListPriced): Amount | null {
  if (call.ended_at === null) return null
  if (call.cache_hit || call.direct_key) return exemptWord(call)
  if (call.list_unpriced === null) return word('noRecord')
  if (call.list_cost_micros === null) return word('unpriced')
  if (call.list_unpriced) return known(call.list_cost_micros, true)
  return call.list_cost_micros === 0 && unmetered(call.usage) ? word('noUsage') : known(call.list_cost_micros)
}

export function attemptSpend(call: Priced, attempt: Pick<CallAttemptRecord, 'cost_micros' | 'price_source'>): Amount | null {
  if (call.ended_at === null) return null
  if (call.pricing_status === null) return word('noRecord')
  if (call.pricing_status === 'exempt') return exemptWord(call)
  if (attempt.cost_micros === null) return word('unpriced')
  return attempt.price_source === null ? word('noUsage') : known(attempt.cost_micros)
}

export function attemptListSpend(call: ListPriced, attempt: Pick<CallAttemptRecord, 'list_cost_micros'> & { usage: UsageMap }): Amount | null {
  if (call.ended_at === null) return null
  if (call.cache_hit || call.direct_key) return exemptWord(call)
  if (call.list_unpriced === null) return word('noRecord')
  if (attempt.list_cost_micros === null) return word('unpriced')
  return attempt.list_cost_micros === 0 && unmetered(attempt.usage) ? word('noUsage') : known(attempt.list_cost_micros)
}

function sumOf(micros: number | null, unpriced: number | null, missing: number | null, usage: UsageMap): Amount | null {
  if (micros === null) return unpriced ? word('unpriced') : missing ? word('noRecord') : null
  if (unpriced) return known(micros, true)
  return micros === 0 && unmetered(usage) ? word('noUsage') : known(micros)
}

export interface SpendTotals extends Record<SpendField, number | null> {
  unpriced_calls: number | null
  cost_missing_calls: number | null
  usage: UsageMap
}

export interface ListSpendTotals {
  list_cost_micros: number | null
  list_unpriced_calls: number | null
  cost_missing_calls: number | null
  usage: UsageMap
}

export const totalSpend = (total: SpendTotals, field: SpendField = 'cost_micros'): Amount | null => sumOf(total[field], total.unpriced_calls, total.cost_missing_calls, total.usage)

export const totalListSpend = (total: ListSpendTotals): Amount | null => sumOf(total.list_cost_micros, total.list_unpriced_calls, total.cost_missing_calls, total.usage)

export const exactForAttempts = (amount: Amount | null, attempts: number | null): Amount | null =>
  amount?.kind === 'known' && (attempts === 0 || (attempts === 1 && amount.micros > 0)) ? { ...amount, atLeast: false } : amount

export interface Shown {
  currency: string
  factor: number
  converted: boolean
}

export function shownIn(rates: RateFields): Shown | null {
  if (rates.currency === null) return null
  const factor = Number(rates.display_rate)
  if (rates.display_currency === null || rates.display_rate === null || !Number.isFinite(factor) || factor <= 0) return { currency: rates.currency, factor: 1, converted: false }
  return { currency: rates.display_currency, factor, converted: rates.display_currency !== rates.currency }
}

export interface MoneyText {
  text: string
  sign: 'exact' | 'atLeast' | 'lessThan'
}

export type Precision = 'total' | 'call'

const CALL_EXTRA_DIGITS = 2
const ROUNDING_SLACK = 1e-7

function moneyFormat(lang: string, currency: string, digits?: number): Intl.NumberFormat {
  return new Intl.NumberFormat(lang, { style: 'currency', currency, ...(digits === undefined ? {} : { minimumFractionDigits: digits, maximumFractionDigits: digits }) })
}

function roundedDown(value: number, digits: number): number {
  const scale = 10 ** digits
  return Math.floor(value * scale + ROUNDING_SLACK) / scale
}

export function moneyText(amount: Extract<Amount, { kind: 'known' }>, shown: Shown, lang: string, precision: Precision = 'total'): MoneyText {
  const digits = (moneyFormat(lang, shown.currency).resolvedOptions().maximumFractionDigits ?? 2) + (precision === 'call' ? CALL_EXTRA_DIGITS : 0)
  const smallest = 10 ** -digits
  const value = (amount.micros / 1_000_000) * shown.factor
  const tiny = value > 0 && value < smallest
  if (amount.atLeast) {
    const kept = tiny ? Math.min(20, Math.ceil(-Math.log10(value))) : digits
    return { text: moneyFormat(lang, shown.currency, kept).format(roundedDown(value, kept)), sign: 'atLeast' }
  }
  return tiny ? { text: moneyFormat(lang, shown.currency, digits).format(smallest), sign: 'lessThan' } : { text: moneyFormat(lang, shown.currency, digits).format(value), sign: 'exact' }
}

import type { RateFields } from '../../data'
import { usageView, type UsageMap } from '../../lib/usage'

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

export const isUnmetered = (usage: UsageMap): boolean => {
  const { total, others } = usageView(usage)
  return total === null && others.length === 0
}

export const isSumKnown = (micros: number | null, unpriced: number | null, usage: UsageMap): boolean => micros !== null && (Boolean(unpriced) || micros !== 0 || !isUnmetered(usage))

export interface Known {
  micros: number
  atLeast?: boolean
}

export interface MoneyText {
  text: string
  sign: 'exact' | 'atLeast' | 'lessThan'
}

export type Precision = 'total' | 'call' | 'headline'

const CALL_EXTRA_DIGITS = 2
const HEADLINE_WHOLE_FROM = 10_000
const ROUNDING_SLACK = 1e-7

function moneyFormat(lang: string, currency: string, digits?: number): Intl.NumberFormat {
  return new Intl.NumberFormat(lang, { style: 'currency', currency, ...(digits === undefined ? {} : { minimumFractionDigits: digits, maximumFractionDigits: digits }) })
}

export const currencySign = (currency: string, lang: string): string => moneyFormat(lang, currency).formatToParts(0).find((part) => part.type === 'currency')?.value ?? currency

function roundedDown(value: number, digits: number): number {
  const scale = 10 ** digits
  return Math.floor(value * scale + ROUNDING_SLACK) / scale
}

function digitsOf(value: number, atLeast: boolean, own: number, precision: Precision): number {
  if (precision === 'call') return own + CALL_EXTRA_DIGITS
  const said = atLeast ? roundedDown(value, own) : Number(value.toFixed(own))
  return precision === 'headline' && said >= HEADLINE_WHOLE_FROM ? 0 : own
}

export function moneyText(amount: Known, shown: Shown, lang: string, precision: Precision = 'total'): MoneyText {
  const value = (amount.micros / 1_000_000) * shown.factor
  const digits = digitsOf(value, amount.atLeast ?? false, moneyFormat(lang, shown.currency).resolvedOptions().maximumFractionDigits ?? 2, precision)
  const smallest = 10 ** -digits
  const tiny = value > 0 && value < smallest
  if (amount.atLeast) {
    const kept = tiny ? Math.min(20, Math.ceil(-Math.log10(value))) : digits
    return { text: moneyFormat(lang, shown.currency, kept).format(roundedDown(value, kept)), sign: 'atLeast' }
  }
  return tiny ? { text: moneyFormat(lang, shown.currency, digits).format(smallest), sign: 'lessThan' } : { text: moneyFormat(lang, shown.currency, digits).format(value), sign: 'exact' }
}

import type { AccountRate, Price, PriceOverride, Pricing, PricingModel } from '../../../data/contract'
import { modelKey } from '../../../data/views/accounts'
import { priceText, timesRate, type PerTokens } from './decimal'

export const AMOUNTS = ['input', 'output', 'cache_read', 'cache_write'] as const
export const FILTERS = ['all', 'unset', 'manual', 'official'] as const
export const EVERY_MODEL = '*'

export type Filter = (typeof FILTERS)[number]
export type Served = PricingModel['accounts'][number]
export type SavedPrice = NonNullable<PriceOverride['price']>
export type Target = Pick<PriceOverride, 'account' | 'upstream_model'>
export type Status = 'unpriced' | 'noList' | 'priced' | 'unused'
export type Overrides = ReadonlyMap<string, PriceOverride>
export interface Told {
  act: 'saved' | 'freed' | 'cleared' | 'undone'
  target: Target
}

export interface Priced {
  currency: string
  price: Price
}

export interface ModelRow {
  kind: 'model'
  key: string
  model: string
  list: Price | null
  listSource: PricingModel['list_price_source']
  listOrigin: PricingModel['list_price_origin']
  accounts: Served[]
  spare: string[]
  status: Status
  manual: boolean
}

export interface AccountPriceRow {
  kind: 'every'
  key: string
  account: string
}

export interface AccountRateRow {
  kind: 'rate'
  key: string
  account: string
  rate: AccountRate | null
}

export type Row = ModelRow | AccountPriceRow | AccountRateRow

const OWN_PRICE: ReadonlySet<string | null> = new Set(['account_model', 'account_default'])
const AMOUNT_KEYS = [...AMOUNTS, 'cache_write_1h'] as const
const byName = (a: string, b: string): number => a.localeCompare(b)
const distinct = <T>(all: readonly T[]): T[] => [...new Set(all)]

export const targetKey = ({ account, upstream_model }: Target): string => JSON.stringify([account, upstream_model === null ? null : modelKey(upstream_model)])
export const rowKeyOf = ({ account, upstream_model }: Target): string => (upstream_model === null || upstream_model === EVERY_MODEL ? targetKey({ account, upstream_model }) : modelKey(upstream_model))
export const targetName = ({ account, upstream_model }: Target): string => [upstream_model === EVERY_MODEL ? null : upstream_model, account].filter((part) => part !== null).join(' · ')
export const overridesOf = (pricing: Pricing): Overrides => new Map((pricing.overrides ?? []).map((o) => [targetKey(o), o]))
export const isFree = (price: Price): boolean => [price, ...price.tiers].every((p) => AMOUNT_KEYS.every((k) => p[k] === 0))
export const isOwnPrice = (account: Served): boolean => OWN_PRICE.has(account.price_source)
export const ratesByAccount = (pricing: Pricing): ReadonlyMap<string, AccountRate> => new Map(pricing.account_rates.map((r) => [r.account, r]))

function savedTarget(account: Served, model: string): Target | null {
  if (account.price_origin !== 'store') return null
  if (account.price_source === 'account_model') return { account: account.account, upstream_model: model }
  if (account.price_source === 'account_default') return { account: account.account, upstream_model: EVERY_MODEL }
  return { account: null, upstream_model: model }
}

const savedAt = (overrides: Overrides, target: Target | null): SavedPrice | null => (target === null ? null : (overrides.get(targetKey(target))?.price ?? null))
const inLedger = (price: Price | null, ledger: string): Priced | null => price && { currency: ledger, price }

function asSaved(saved: SavedPrice | null, resolved: Priced | null, view: string): Priced | null {
  if (saved === null || (resolved !== null && saved.currency !== view)) return resolved
  return { currency: saved.currency, price: saved }
}

export const listPriced = (row: ModelRow, overrides: Overrides, ledger: string, view: string): Priced | null =>
  asSaved(row.listOrigin === 'store' || row.status === 'unused' ? savedAt(overrides, { account: null, upstream_model: row.model }) : null, inLedger(row.list, ledger), view)

export const accountPriced = (account: Served, model: string, overrides: Overrides, ledger: string, view: string): Priced | null => asSaved(savedAt(overrides, savedTarget(account, model)), inLedger(account.price, ledger), view)

export const savedPriced = (overrides: Overrides, target: Target): Priced | null => asSaved(savedAt(overrides, target), null, '')

const statusOf = (accounts: readonly Served[], list: Price | null): Status => (accounts.length === 0 ? 'unused' : accounts.some((a) => a.price === null) ? 'unpriced' : list === null ? 'noList' : 'priced')

interface Gathered {
  model: string
  served: PricingModel[]
  accounts: Map<string, Served>
  named: Set<string>
  manual: boolean
}

function gather(pricing: Pricing, kept: readonly Target[]): Map<string, Gathered> {
  const all = new Map<string, Gathered>()
  const at = (model: string): Gathered => {
    const key = modelKey(model)
    const entry = all.get(key) ?? { model: model.trim(), served: [], accounts: new Map(), named: new Set<string>(), manual: false }
    all.set(key, entry)
    return entry
  }
  for (const m of pricing.models) {
    const entry = at(m.upstream_model)
    entry.served.push(m)
    for (const a of m.accounts) if (!entry.accounts.has(a.account) || a.price === null) entry.accounts.set(a.account, a)
  }
  for (const { account, upstream_model } of [...(pricing.overrides ?? []), ...kept]) {
    if (upstream_model === null || upstream_model === EVERY_MODEL) continue
    const entry = at(upstream_model)
    entry.manual = true
    if (account !== null) entry.named.add(account)
  }
  return all
}

function modelRow(key: string, { model, served, accounts: byId, named, manual }: Gathered, rated: ReadonlyMap<string, AccountRate>): ModelRow {
  const accounts = [...byId.values()].sort((a, b) => byName(a.account, b.account))
  const listed = served.find((m) => m.list_price !== null) ?? null
  return {
    kind: 'model',
    key,
    model,
    list: listed?.list_price ?? null,
    listSource: listed?.list_price_source ?? null,
    listOrigin: listed?.list_price_origin ?? null,
    accounts,
    spare: [...named].filter((id) => !byId.has(id)).sort(byName),
    status: statusOf(accounts, listed?.list_price ?? null),
    manual: manual || listed?.list_price_source === 'model_default' || accounts.some((a) => isOwnPrice(a) || (a.price_source === 'catalog' && rated.has(a.account))),
  }
}

export function rowsOf(pricing: Pricing, kept: readonly Target[]): Row[] {
  const rated = ratesByAccount(pricing)
  const written = [...(pricing.overrides ?? []), ...kept]
  const accountsOf = (model: string | null): string[] => written.flatMap((o) => (o.account !== null && o.upstream_model === model ? [o.account] : []))
  const every = distinct(accountsOf(EVERY_MODEL)).sort(byName)
  const rates = distinct([...rated.keys(), ...accountsOf(null)]).sort(byName)
  return [
    ...[...gather(pricing, kept)].map(([key, entry]) => modelRow(key, entry, rated)),
    ...every.map((account): Row => ({ kind: 'every', key: targetKey({ account, upstream_model: EVERY_MODEL }), account })),
    ...rates.map((account): Row => ({ kind: 'rate', key: targetKey({ account, upstream_model: null }), account, rate: rated.get(account) ?? null })),
  ]
}

const RANK: Record<Status, number> = { unpriced: 0, noList: 1, priced: 2, unused: 3 }
const LAST = 4
export const rankOf = (row: ModelRow | null): number => (row === null ? LAST : RANK[row.status])
export const inOrder = (rows: readonly Row[], held: ReadonlyMap<string, number>): Row[] => {
  const rank = (row: Row): number => held.get(row.key) ?? rankOf(row.kind === 'model' ? row : null)
  const name = (row: Row): string => (row.kind === 'model' ? row.model : row.account)
  return [...rows].sort((a, b) => rank(a) - rank(b) || byName(name(a), name(b)))
}

function partOf(row: Row): Filter {
  if (row.kind !== 'model' || row.status === 'unused') return 'manual'
  if (row.status !== 'priced') return 'unset'
  return row.manual ? 'manual' : 'official'
}

export const fits = (row: Row, filter: Filter): boolean => filter === 'all' || filter === partOf(row)

export function isNamed(row: Row, query: string): boolean {
  const needle = query.trim().toLowerCase()
  const names = row.kind === 'model' ? [row.model, ...row.accounts.map((a) => a.account), ...row.spare] : [row.account]
  return needle === '' || names.some((name) => name.toLowerCase().includes(needle))
}

export type After = 'every' | 'all' | 'official' | 'highest' | 'none' | 'unsure' | 'mixed' | 'rate'

export function afterClear({ account, upstream_model }: Target, row: ModelRow | null, overrides: Overrides): After {
  if (upstream_model === null) return 'rate'
  if (upstream_model === EVERY_MODEL) return 'mixed'
  if (account === null || row === null) return 'unsure'
  if (overrides.get(targetKey({ account, upstream_model: EVERY_MODEL }))?.problem === null) return 'every'
  if (row.list !== null) return row.listSource === 'model_default' ? 'all' : 'official'
  return row.accounts.some((a) => a.account !== account && isOwnPrice(a)) ? 'highest' : 'none'
}

export function toldKey({ act, target: { account, upstream_model } }: Told, { models, overrides }: Pricing): string | null {
  if (act !== 'cleared') return `done.${act}`
  if (overrides?.some((o) => targetKey(o) === targetKey({ account, upstream_model }))) return null
  const prices = models
    .filter((m) => upstream_model === EVERY_MODEL || (upstream_model !== null && modelKey(m.upstream_model) === modelKey(upstream_model)))
    .flatMap((m) => (account === null ? [m.list_price] : m.accounts.filter((a) => a.account === account).map((a) => a.price)))
  const isBare = prices.includes(null) || (upstream_model !== null && upstream_model !== EVERY_MODEL && prices.length === 0)
  if (!isBare) return 'done.cleared'
  return upstream_model === EVERY_MODEL ? 'done.someBare' : 'done.bare'
}

export type Rates = Pick<Pricing, 'currency' | 'display_currency' | 'display_rate' | 'conversion_rates'>

function pairOf(rates: Rates, from: string, to: string): { from: string; to: string } | null {
  const perLedger = new Map([[rates.currency, '1'], ...(rates.display_currency !== null && rates.display_rate !== null ? [[rates.display_currency, rates.display_rate] as const] : [])])
  const perDollar = new Map([['USD', '1'], ...rates.conversion_rates.map((c) => [c.currency, c.rate] as const)])
  for (const known of [perLedger, perDollar]) {
    const [a, b] = [known.get(from), known.get(to)]
    if (a !== undefined && b !== undefined) return { from: a, to: b }
  }
  return null
}

const PICKS = ['CNY', 'USD']
export const currenciesOf = (rates: Rates, own?: string): string[] => distinct([...PICKS, rates.display_currency ?? rates.currency, rates.currency, own ?? rates.currency])
export const viewCurrencies = (rates: Rates): string[] => currenciesOf(rates).filter((c) => c === rates.currency || pairOf(rates, rates.currency, c) !== null)
export const currencyOf = (rates: Rates): string => (rates.display_currency !== null && viewCurrencies(rates).includes(rates.display_currency) ? rates.display_currency : rates.currency)

export function inCurrency(micros: number, from: string, to: string, rates: Rates): number | null {
  const pair = from === to ? null : pairOf(rates, from, to)
  return from === to ? micros : pair && timesRate(micros, pair.to, pair.from)
}

const EXACT = { minimumFractionDigits: 2, maximumFractionDigits: 9 }
const ROUNDED = { minimumFractionDigits: 2, maximumFractionDigits: 4 }
const TINY = { maximumSignificantDigits: 3 }
const TINY_BELOW = 0.01

export interface PriceView {
  currency: string
  per: PerTokens
}

export function figure(micros: number, from: string, view: PriceView, rates: Rates, lang: string): string {
  const converted = inCurrency(micros, from, view.currency, rates)
  const text = priceText(converted ?? micros, view.per)
  const isExact = from === view.currency || converted === null || converted === 0
  const shown = new Intl.NumberFormat(lang, isExact ? EXACT : Number(text) < TINY_BELOW ? TINY : ROUNDED).format(text as Intl.StringNumericLiteral)
  return converted === null ? `${shown} ${from}` : shown
}

export const signOf = (currency: string, lang: string): string =>
  new Intl.NumberFormat(lang, { style: 'currency', currency, currencyDisplay: 'narrowSymbol' }).formatToParts(0).find((part) => part.type === 'currency')?.value ?? currency

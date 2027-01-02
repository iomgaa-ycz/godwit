import type { AccountRate, Pricing } from '../../../data/contract'
import { accountPriced, EVERY_MODEL, listPriced, overridesOf, ratesByAccount, savedPriced, targetKey, type ModelRow, type Overrides, type Priced, type Row, type Served, type Target } from './prices'

interface Basis {
  key: string
  priced: Priced | null
  nested: boolean
}

export type TierLine = Basis & { kind: 'tier'; above: number }
export type TargetLine = Basis & { target: Target } & ({ kind: 'model'; row: ModelRow } | { kind: 'account'; row: ModelRow; account: Served } | { kind: 'spare'; row: ModelRow } | { kind: 'every' } | { kind: 'rate' })
export type Line = TierLine | TargetLine

export interface Book {
  pricing: Pricing
  overrides: Overrides
  rates: ReadonlyMap<string, AccountRate>
  gone: ReadonlySet<string>
}

export const bookOf = (pricing: Pricing): Book => ({ pricing, overrides: overridesOf(pricing), rates: ratesByAccount(pricing), gone: new Set(pricing.unmatched_accounts) })

const withTiers = (line: TargetLine): Line[] => {
  const { priced, key, nested } = line
  if (priced === null) return [line]
  return [line, ...priced.price.tiers.map((tier): TierLine => ({ kind: 'tier', key: `${key}>${tier.above}`, above: tier.above, nested, priced: { currency: priced.currency, price: { ...tier, tiers: [] } } }))]
}

export function linesOf(row: Row, { pricing: { currency: ledger }, overrides }: Book, view: string, isOpen: boolean): Line[] {
  if (row.kind === 'every') {
    const target = { account: row.account, upstream_model: EVERY_MODEL }
    return withTiers({ kind: 'every', key: row.key, target, nested: false, priced: savedPriced(overrides, target) })
  }
  if (row.kind === 'rate') return [{ kind: 'rate', key: row.key, target: { account: row.account, upstream_model: null }, nested: false, priced: null }]
  const head: TargetLine = { kind: 'model', key: row.key, row, target: { account: null, upstream_model: row.model }, nested: false, priced: listPriced(row, overrides, ledger, view) }
  if (!isOpen) return [head]
  const at = (account: string): Target => ({ account, upstream_model: row.model })
  return [
    ...withTiers(head),
    ...row.accounts.flatMap((account) => withTiers({ kind: 'account', key: `${row.key}/${account.account}`, row, account, target: at(account.account), nested: true, priced: accountPriced(account, row.model, overrides, ledger, view) })),
    ...row.spare.flatMap((account) => withTiers({ kind: 'spare', key: `${row.key}/${account}`, row, target: at(account), nested: true, priced: savedPriced(overrides, at(account)) })),
  ]
}

export const brokenCurrency = (overrides: Overrides, target: Target): string | null => {
  const own = overrides.get(targetKey(target))
  return own?.problem ? (own.price?.currency ?? null) : null
}

export const editTarget = (line: TargetLine): Target => {
  const broken = line.kind === 'model' && line.row.list !== null ? line.row.accounts.find((a) => a.price === null) : undefined
  return broken ? { ...line.target, account: broken.account } : line.target
}

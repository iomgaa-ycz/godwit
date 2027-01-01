import type { AccountRate, DeletePriceOverrideBody, Price, PriceOverride, PriceOverrideResult, RateFields, SetPriceOverrideBody } from '../../data/contract'
import { at } from './samples'

const MOST = 1_000
const PRICE_RATE = /^((0|[1-9][0-9]{0,2})(\.[0-9]{1,3})?|1000(\.0{1,3})?)$/
const refuse = (code: string, status: number): never => {
  throw { code, status }
}

type Target = Pick<PriceOverride, 'account' | 'upstream_model'>
const nameOf = (model: string | null): string | null => model?.trim().toLowerCase() ?? null
const aims =
  (target: Target) =>
  (o: Target): boolean =>
    o.account === target.account && nameOf(o.upstream_model) === nameOf(target.upstream_model)
const targetOf = (body: DeletePriceOverrideBody): Target => {
  if (body.account === undefined && (body.upstream_model === undefined || body.upstream_model === '*')) refuse('bad_request', 400)
  return { account: body.account ?? null, upstream_model: body.upstream_model?.trim() ?? null }
}

function completed(price: NonNullable<SetPriceOverrideBody['price']>, model: string | null): NonNullable<PriceOverride['price']> {
  const hour = <T extends { input: number; cache_write: number; cache_write_1h?: number }>(o: T) => ({ ...o, cache_write_1h: o.cache_write_1h ?? (nameOf(model)?.includes('claude') && o.cache_write > 0 ? o.input * 2 : o.cache_write) })
  return { ...hour(price), tiers: (price.tiers ?? []).map(hour) }
}

export function overrideStore(rates: RateFields) {
  let all: PriceOverride[] = []
  let writes = 0

  const converted = ({ currency, tiers, ...amounts }: NonNullable<PriceOverride['price']>): Price | null => {
    const rate = currency === rates.currency ? 1 : currency === rates.display_currency ? Number(rates.display_rate) : 0
    if (rate === 0) return null
    const by = <T extends object>(o: T): T => Object.fromEntries(Object.entries(o).map(([k, v]) => [k, k === 'above' ? v : Math.round(v / rate)])) as T
    return { ...by(amounts), tiers: tiers.map(by) }
  }
  const wrote = (revision: number | null): PriceOverrideResult => ({ revision, price_version: version() })
  const version = (): string => `feed${(0xbeef + writes).toString(16).padStart(8, '0')}`

  return {
    version,
    list: (): PriceOverride[] => structuredClone(all).sort((a, b) => `${a.account ?? ''} ${a.upstream_model ?? ''}`.localeCompare(`${b.account ?? ''} ${b.upstream_model ?? ''}`)),
    rates: (): AccountRate[] => all.flatMap((o) => (o.account !== null && o.price_rate !== null ? [{ account: o.account, price_rate: o.price_rate, origin: 'store' as const }] : [])).sort((a, b) => a.account.localeCompare(b.account)),
    price: (account: string | null, upstream_model: string): Price | null => {
      const price = all.find(aims({ account, upstream_model }))?.price
      return price ? converted(price) : null
    },
    rate: (account: string): number | null => {
      const rate = all.find(aims({ account, upstream_model: null }))?.price_rate
      return rate === undefined || rate === null ? null : Number(rate)
    },
    set: (body: SetPriceOverrideBody, accounts: readonly string[]): PriceOverrideResult => {
      const target = targetOf(body)
      const asRate = target.upstream_model === null
      if (asRate === (body.price !== undefined) || asRate !== (body.price_rate !== undefined) || (asRate && !PRICE_RATE.test(body.price_rate ?? ''))) refuse('bad_request', 400)
      if (target.account !== null && !accounts.includes(target.account)) refuse('account_not_found', 404)
      const price = body.price ? completed(body.price, target.upstream_model) : null
      if (price !== null && converted(price) === null) refuse('price_not_convertible', 400)
      const now = all.find(aims(target))
      if ((now?.revision ?? null) !== body.expected_revision) refuse('revision_conflict', 409)
      if (!now && all.length >= MOST) refuse('too_many_overrides', 409)
      const revision = ++writes
      all = [...all.filter((o) => o !== now), { ...target, price, price_rate: asRate ? String(Number(body.price_rate)) : null, revision, updated_at: at(0).replace(/Z$/, '.000Z'), problem: null }]
      return wrote(revision)
    },
    clear: (body: DeletePriceOverrideBody): PriceOverrideResult => {
      const now = all.find(aims(targetOf(body))) ?? refuse('not_found', 404)
      if (now.revision !== body.expected_revision) refuse('revision_conflict', 409)
      writes++
      all = all.filter((o) => o !== now)
      return wrote(null)
    },
  }
}

export type OverrideStore = ReturnType<typeof overrideStore>

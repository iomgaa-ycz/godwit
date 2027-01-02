import type { TFunction } from 'i18next'
import type { AccountRate, Price, PriceSource, PricingModel } from '../../../data/contract'
import { isFree } from './prices'

interface Origin {
  price: Price
  source: PriceSource | null
  origin: PricingModel['list_price_origin']
  rate?: AccountRate
}

const baseOf = (t: TFunction, { source, origin }: Origin): string => {
  if (source === null) return t('from.list')
  if (source === 'catalog') return t('from.catalog')
  return t(source === 'highest_known' ? 'from.highest' : `from.${origin ?? 'config'}`)
}

export function fromText(t: TFunction, from: Origin): string {
  const base = baseOf(t, from)
  const scaled = from.source === 'catalog' && from.rate ? t('from.times', { from: base, rate: from.rate.price_rate }) : base
  return isFree(from.price) ? t('from.free', { from: scaled }) : scaled
}

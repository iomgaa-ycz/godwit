import type { PriceOverride } from '../../../data/contract'
import { scalar } from '../../../data/views/rules'
import { priceText } from './decimal'
import { FIELDS } from './draft'
import type { SavedPrice } from './prices'

const HEAD = ['plugins:', '  - id: pricing', '    config:']
const STEP = '  '
const MODELS_AT = STEP.repeat(3)

const inside = (lines: readonly string[]): string[] => lines.map((line) => STEP + line)
const amountsOf = (price: Omit<SavedPrice, 'currency' | 'tiers'>): string[] => FIELDS.map((field) => `${field}: ${priceText(price[field], 'million')}`)

function priceLines({ currency, tiers, ...amounts }: SavedPrice): string[] {
  const steps = tiers.flatMap(({ above, ...tier }) => [`- above: ${above}`, ...inside(amountsOf(tier))])
  return [`currency: ${currency}`, ...amountsOf(amounts), ...(tiers.length > 0 ? ['tiers:', ...inside(steps)] : [])]
}

const modelLines = (all: readonly PriceOverride[]): string[] =>
  all.flatMap((o) => (o.price === null || o.upstream_model === null ? [] : [`${scalar(o.upstream_model)}:`, ...inside(priceLines(o.price))]))

const section = (key: string, lines: readonly string[]): string[] => (lines.length === 0 ? [] : [`${key}:`, ...inside(lines)])

function accountLines(all: readonly PriceOverride[]): string[] {
  const ids = [...new Set(all.flatMap((o) => o.account ?? []))].sort()
  return ids.flatMap((id) => {
    const own = all.filter((o) => o.account === id)
    return [`${scalar(id)}:`, ...inside([...own.flatMap((o) => (o.price_rate === null ? [] : [`price_rate: ${o.price_rate}`])), ...section('models', modelLines(own))])]
  })
}

export const isExportable = (o: PriceOverride): boolean => o.problem === null

export function pricingYaml(overrides: readonly PriceOverride[]): string | null {
  const all = overrides.filter(isExportable)
  if (all.length === 0) return null
  const lines = [...section('models', modelLines(all.filter((o) => o.account === null))), ...section('accounts', accountLines(all))]
  return [...HEAD, ...lines.map((line) => MODELS_AT + line)].join('\n')
}

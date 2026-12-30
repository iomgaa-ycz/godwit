import type { PricingModel } from '../../../data/contract'
import { modelKey } from '../../../data/views/accounts'
import { scalar } from '../../../data/views/rules'

export interface UnpricedModel {
  model: string
  accounts: string[]
}

export const PRICE_SLOT = 'PRICE'
const FIELDS = ['input', 'output', 'cache_read', 'cache_write'] as const

export function unpricedModels(models: readonly PricingModel[]): UnpricedModel[] {
  const byKey = new Map<string, { model: string; accounts: Set<string> }>()
  for (const m of models) {
    const bare = m.accounts.filter((a) => a.price === null).map((a) => a.account)
    if (bare.length === 0) continue
    const key = modelKey(m.upstream_model)
    const entry = byKey.get(key) ?? { model: m.upstream_model, accounts: new Set<string>() }
    for (const a of bare) entry.accounts.add(a)
    byKey.set(key, entry)
  }
  return [...byKey.values()].map(({ model, accounts }) => ({ model, accounts: [...accounts].sort() }))
}

const inPlugin = (lines: readonly string[]): string => ['plugins:', '  - id: pricing', '    config:', ...lines].join('\n')

const priced = (model: string, indent: string): string[] => [`${indent}${scalar(model)}:`, ...FIELDS.map((field) => `${indent}  ${field}: ${PRICE_SLOT}`)]

export const modelsSnippet = (bare: readonly UnpricedModel[]): string => inPlugin(['      models:', ...bare.flatMap(({ model }) => priced(model, '        '))])

export function accountsSnippet(bare: readonly UnpricedModel[]): string {
  const accounts = [...new Set(bare.flatMap((m) => m.accounts))].sort()
  return inPlugin([
    '      accounts:',
    ...accounts.flatMap((account) => [
      `        ${scalar(account)}:`,
      '          models:',
      ...bare.filter((m) => m.accounts.includes(account)).flatMap(({ model }) => priced(model, '            ')),
    ]),
  ])
}

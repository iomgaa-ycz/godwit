import type { PricingModel } from '../../../data/contract'
import { modelKey } from '../../../data/views/accounts'

export interface UnpricedModel {
  model: string
  accounts: string[]
}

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

import type { Context } from '@deepseek-ai/cordis'
import { registerSlot, whenCapability } from '../../../runtime'
import { usePricingAttention } from './attention'
import { OverviewSpendSlot } from './SpendSlot'

export function registerPricingOverview(ctx: Context): void {
  registerSlot(ctx, 'overview:attention', { id: 'pricing', order: 30, useReport: usePricingAttention })
  whenCapability(ctx, { name: 'pricing:overview-spend', role: 'admin', feature: ['pricing', 'ledger'], permission: 'calls.read_all' }, (sub) => {
    registerSlot(sub, 'overview:hero', { id: 'pricing-spend', order: 20, render: (props) => <OverviewSpendSlot {...props} /> })
  })
}

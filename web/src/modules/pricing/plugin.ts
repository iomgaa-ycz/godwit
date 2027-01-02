import type { Context } from '@deepseek-ai/cordis'
import { whenCapability } from '../../runtime'
import { registerPricingAccounts } from './accounts/register'
import { registerPricingCalls } from './calls/register'
import { registerPricingMember } from './member/register'
import { registerPricingOverview } from './overview/register'
import { registerPricingProjects } from './projects/register'
import { registerPricingSettings } from './settings/register'
import './shared/i18n'
import { registerSpendExample } from './shared/SpendExample'

export function pricingModule(ctx: Context): void {
  whenCapability(ctx, { name: 'pricing:overview', role: 'admin', feature: 'pricing', permission: 'gateway.read' }, registerPricingOverview)
  whenCapability(ctx, { name: 'pricing:settings', role: 'admin', feature: 'pricing', permission: 'gateway.read' }, registerPricingSettings)
  whenCapability(ctx, { name: 'pricing:calls', role: 'admin', feature: ['pricing', 'ledger'], permission: 'calls.read_all' }, registerPricingCalls)
  whenCapability(ctx, { name: 'pricing:projects', role: 'admin', feature: ['pricing', 'ledger'], permission: 'calls.read_all' }, registerPricingProjects)
  whenCapability(ctx, { name: 'pricing:accounts', role: 'admin', feature: ['pricing', 'ledger'], permission: ['accounts.read_all', 'calls.read_all'] }, registerPricingAccounts)
  whenCapability(ctx, { name: 'pricing:member', role: 'member', feature: ['pricing', 'ledger'], permission: 'calls.read_own' }, registerPricingMember)
  whenCapability(ctx, { name: 'pricing:kit', role: 'admin', feature: ['pricing', 'ledger'], permission: 'calls.read_all' }, registerSpendExample)
}

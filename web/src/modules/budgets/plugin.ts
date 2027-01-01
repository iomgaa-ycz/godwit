import type { Context } from '@deepseek-ai/cordis'
import { Gauge } from 'lucide-react'
import { BUDGETS_GATE, MY_BUDGETS_GATE, registerSlot, whenCapability } from '../../runtime'
import { registerBudgetsKeys } from './keys/register'
import { registerBudgetsMember } from './member/register'
import { registerBudgetsOverview } from './overview/register'
import { registerBudgetsProjects } from './projects/register'
import { registerBudgetExample } from './shared/BudgetExample'
import './shared/i18n'

export function budgetsModule(ctx: Context): void {
  whenCapability(ctx, { name: 'budgets:nav', role: 'admin', ...BUDGETS_GATE }, (sub) => {
    registerSlot(sub, 'nav', {
      id: 'budgets',
      group: 'usage',
      order: 46,
      to: '/budgets',
      labelKey: 'nav.budgets',
      icon: Gauge,
      prefetchKey: 'budgets',
      match: (path) => path === '/budgets' || path.startsWith('/budgets/'),
    })
  })
  whenCapability(ctx, { name: 'budgets:overview', role: 'admin', ...BUDGETS_GATE }, registerBudgetsOverview)
  whenCapability(ctx, { name: 'budgets:projects', role: 'admin', ...BUDGETS_GATE }, registerBudgetsProjects)
  whenCapability(ctx, { name: 'budgets:keys', role: 'admin', ...BUDGETS_GATE }, registerBudgetsKeys)
  whenCapability(ctx, { name: 'budgets:member', role: 'member', ...MY_BUDGETS_GATE }, registerBudgetsMember)
  whenCapability(ctx, { name: 'budgets:kit', role: 'admin', ...BUDGETS_GATE }, registerBudgetExample)
}

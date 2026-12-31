import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { KeyBudgets } from './KeyBudgets'
import { HomeCount, HomeProgress, ProjectCount, ProjectProgress } from './Overview'

export function registerBudgetsMember(ctx: Context): void {
  registerSlot(ctx, 'my:home:metrics', { id: 'budgets', order: 20, render: () => <HomeCount />, foot: (props) => <HomeProgress {...props} /> })
  registerSlot(ctx, 'my:project:metrics', { id: 'budgets', order: 20, render: (props) => <ProjectCount {...props} />, foot: (props) => <ProjectProgress {...props} /> })
  registerSlot(ctx, 'my:key:sections', { id: 'budgets', order: 10, render: (props) => <KeyBudgets {...props} /> })
}

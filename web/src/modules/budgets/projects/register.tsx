import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { ProjectBudgets, ProjectBudgetsFoot } from './ProjectBudgets'

export function registerBudgetsProjects(ctx: Context): void {
  registerSlot(ctx, 'project:metrics', {
    id: 'budgets',
    order: 20,
    render: (props) => <ProjectBudgets {...props} />,
    foot: (props) => <ProjectBudgetsFoot {...props} />,
  })
}

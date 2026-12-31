import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { ProjectSpend, ProjectSpendFoot } from './ProjectSpend'

export function registerPricingProjects(ctx: Context): void {
  registerSlot(ctx, 'project:metrics', {
    id: 'spend',
    order: 10,
    render: (props) => <ProjectSpend {...props} />,
    foot: ({ stats }) => (stats ? <ProjectSpendFoot stats={stats} /> : null),
  })
}

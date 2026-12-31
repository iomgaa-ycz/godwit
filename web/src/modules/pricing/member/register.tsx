import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { callListSpend } from '../shared/amount'
import { RateNote } from '../../../components/money/RateNote'
import { SpendCell } from '../shared/Spend'
import { AttemptSpend, CallSpend, HomeSpend, ListSpendLabel, OwnSpendFoot, ProjectSpend } from './OwnSpend'

const SPEND = { id: 'pricing', order: 10 } as const

export function registerPricingMember(ctx: Context): void {
  registerSlot(ctx, 'my:home:metrics', {
    ...SPEND,
    render: (props) => <HomeSpend {...props} />,
    foot: ({ stats }) => (stats ? <OwnSpendFoot stats={stats} search={{ period: '7d' }} /> : null),
  })
  registerSlot(ctx, 'my:project:metrics', {
    ...SPEND,
    render: (props) => <ProjectSpend {...props} />,
    foot: ({ project, stats }) => (stats ? <OwnSpendFoot stats={stats} search={{ project }} /> : null),
  })
  registerSlot(ctx, 'my:calls:columns', {
    ...SPEND,
    width: 144,
    header: () => <ListSpendLabel />,
    cell: (row, rates) => <SpendCell label="listSpend" amount={callListSpend(row)} rates={rates} />,
    foot: (rates) => (
      <div className="border-t border-line px-4 py-2.5">
        <RateNote rates={rates} audience="member" />
      </div>
    ),
  })
  registerSlot(ctx, 'my:call:sections', { ...SPEND, render: (props) => <CallSpend {...props} /> })
  registerSlot(ctx, 'my:call:attempt', { ...SPEND, render: (props) => <AttemptSpend {...props} /> })
}

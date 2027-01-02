import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { callListSpend } from '../shared/amount'
import { AttemptSpend, CallSpend, HomeSpend, ListSpendCell, ListSpendHead, ProjectSpend } from './OwnSpend'

const SPEND = { id: 'pricing', order: 10 } as const

export function registerPricingMember(ctx: Context): void {
  registerSlot(ctx, 'my:home:metrics', { ...SPEND, render: (props) => <HomeSpend {...props} /> })
  registerSlot(ctx, 'my:project:metrics', { ...SPEND, render: (props) => <ProjectSpend {...props} /> })
  registerSlot(ctx, 'my:calls:columns', {
    ...SPEND,
    width: 144,
    header: (rates) => <ListSpendHead rates={rates} />,
    cell: (row, rates) => <ListSpendCell amount={callListSpend(row)} rates={rates} />,
  })
  registerSlot(ctx, 'my:call:sections', { ...SPEND, render: (props) => <CallSpend {...props} /> })
  registerSlot(ctx, 'my:call:attempt', { ...SPEND, render: (props) => <AttemptSpend {...props} /> })
}

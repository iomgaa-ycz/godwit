import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { callSpend } from '../shared/amount'
import { SpendCell } from '../shared/Spend'
import { AttemptSpend } from './AttemptSpend'
import { CallSpendHead } from './CallColumn'
import { CallSpend } from './CallSpend'

export function registerPricingCalls(ctx: Context): void {
  registerSlot(ctx, 'calls:columns', {
    id: 'spend',
    order: 10,
    width: 136,
    header: (rates) => <CallSpendHead rates={rates} />,
    cell: (call, rates) => <SpendCell label="spend" amount={callSpend(call)} rates={rates} />,
  })
  registerSlot(ctx, 'call:sections', { id: 'spend', order: 10, render: ({ call }) => <CallSpend call={call} /> })
  registerSlot(ctx, 'call:attempt', { id: 'spend', order: 10, render: ({ call, record }) => <AttemptSpend call={call} record={record} /> })
}

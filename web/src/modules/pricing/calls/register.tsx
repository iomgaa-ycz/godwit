import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { callSpend } from '../shared/amount'
import { SpendCell } from '../shared/Spend'
import { AttemptSpend } from './AttemptSpend'
import { CallSpendHead } from './CallColumn'
import { CallSpend } from './CallSpend'
import { TableNote } from './TableNote'

export function registerPricingCalls(ctx: Context): void {
  registerSlot(ctx, 'calls:columns', {
    id: 'spend',
    order: 10,
    width: 136,
    header: () => <CallSpendHead />,
    cell: (call, rates) => <SpendCell label="spend" amount={callSpend(call)} rates={rates} />,
    foot: (rates) => <TableNote rates={rates} />,
  })
  registerSlot(ctx, 'call:sections', { id: 'spend', order: 10, render: ({ call }) => <CallSpend call={call} /> })
  registerSlot(ctx, 'call:attempt', { id: 'spend', order: 10, render: ({ call, record }) => <AttemptSpend call={call} record={record} /> })
}

import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { AccountSpend, AccountSpendFoot, AccountSpendHead } from './AccountSpend'

export function registerPricingAccounts(ctx: Context): void {
  registerSlot(ctx, 'accounts:columns', {
    id: 'spend',
    order: 10,
    width: 136,
    header: () => <AccountSpendHead />,
    cell: (account, context) => <AccountSpend account={account.id} {...context} />,
    foot: ({ day }) => <AccountSpendFoot day={day} />,
  })
}

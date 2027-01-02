import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { AccountSpend, AccountSpendHead } from './AccountSpend'

export function registerPricingAccounts(ctx: Context): void {
  registerSlot(ctx, 'accounts:columns', {
    id: 'spend',
    order: 10,
    header: () => <AccountSpendHead />,
    cell: (account, context) => <AccountSpend account={account.id} {...context} />,
  })
}

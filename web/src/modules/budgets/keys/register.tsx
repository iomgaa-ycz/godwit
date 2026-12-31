import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { KeyBudgets } from './KeyBudgets'

export function registerBudgetsKeys(ctx: Context): void {
  registerSlot(ctx, 'key:sections', { id: 'budgets', order: 10, render: (props) => <KeyBudgets {...props} /> })
}

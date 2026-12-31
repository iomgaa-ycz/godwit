import type { Context } from '@deepseek-ai/cordis'
import { registerSlot } from '../../../runtime'
import { useBudgetsAttention } from './attention'

export function registerBudgetsOverview(ctx: Context): void {
  registerSlot(ctx, 'overview:attention', { id: 'budgets', order: 40, useReport: useBudgetsAttention })
}

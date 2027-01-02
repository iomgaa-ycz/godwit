import type { Context } from '@deepseek-ai/cordis'
import { useBudgets } from '../../../data'
import { registerSlot } from '../../../runtime'
import { BudgetPeek } from './BudgetPeek'
import { useBudgetWords } from './words'

function BudgetExample() {
  const words = useBudgetWords('admin')
  const answer = useBudgets().data
  const rule = answer?.rules[0]
  if (answer === undefined || rule === undefined) return null
  return (
    <BudgetPeek rule={rule} settings={answer}>
      {words.limit(rule)}
    </BudgetPeek>
  )
}

export function registerBudgetExample(ctx: Context): void {
  registerSlot(ctx, 'kit:figures', { id: 'budget', order: 20, render: () => <BudgetExample /> })
}

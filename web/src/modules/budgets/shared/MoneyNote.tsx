import { RateNote } from '../../../components/money/RateNote'
import type { RateFields } from '../../../data'
import { ratesOf, type AnyBudget } from './rules'

export function BudgetMoneyNote({ rules, rates, plan = false, isRated = false }: { rules: readonly AnyBudget[]; rates: RateFields; plan?: boolean; isRated?: boolean }) {
  const money = rules.filter((r) => r.metric === 'list_cost')
  const shown = money.find((r) => r.cap_currency === rates.currency) ?? money[0]
  if (shown === undefined) return null
  const own = ratesOf(rates, shown)
  return <RateNote rates={isRated ? { ...own, display_currency: null } : own} audience="member" plan={plan && !isRated} />
}

import type { MyBudgetsAnswer } from '../../../data'
import { useHasFeature } from '../../../runtime'
import { BudgetFootnotes } from '../shared/Footnotes'
import { BudgetMoneyNote } from '../shared/MoneyNote'
import type { MemberBudget } from './pick'

export function BudgetNotes({ rules, settings, isRated = false }: { rules: readonly MemberBudget[]; settings: MyBudgetsAnswer; isRated?: boolean }) {
  const besideCalls = useHasFeature('ledger')
  return (
    <div className="mbuds__notes">
      {isRated ? null : <BudgetMoneyNote rules={rules} rates={settings} />}
      <BudgetFootnotes rules={rules} settings={settings} besideCalls={besideCalls} />
    </div>
  )
}

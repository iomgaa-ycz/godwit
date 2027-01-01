import { useTranslation } from 'react-i18next'
import './budgets.css'
import { NS_BUDGETS } from './i18n'
import { isByCalendar, type AnyBudget, type BudgetSettings } from './rules'
import { useBudgetWords } from './words'

export function BudgetFootnotes({ rules, settings, besideCalls }: { rules: readonly AnyBudget[]; settings: BudgetSettings; besideCalls: boolean }) {
  const { t } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords('admin')
  const hasTokens = rules.some((r) => r.metric === 'tokens')
  const { timezone: zone, token_weights: weights } = settings
  const notes = [
    ...(hasTokens ? [words.weights(weights)] : []),
    ...(hasTokens && besideCalls ? [t('weights.apart')] : []),
    ...(besideCalls ? [t('use.timing')] : []),
    ...(rules.some(isByCalendar) ? [zone === 'Local' ? t('use.localZone') : t('use.zone', { zone })] : []),
  ]
  if (rules.length === 0 || notes.length === 0) return null
  return (
    <p className="bnotes">
      {notes.map((note) => (
        <span key={note}>{note}</span>
      ))}
    </p>
  )
}

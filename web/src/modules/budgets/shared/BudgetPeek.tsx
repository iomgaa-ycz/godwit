import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useMoneyNotes } from '../../../components/money/RateNote'
import { FigurePeek } from '../../../components/ui/figure'
import { useHasFeature } from '../../../runtime'
import { NS_BUDGETS } from './i18n'
import { inCurrency, isByCalendar, ratesOf, type AnyBudget, type BudgetSettings } from './rules'
import { useBudgetWords } from './words'

export type BudgetTopic = 'weights' | 'timing' | 'zone' | 'money'

const ALL_TOPICS: readonly BudgetTopic[] = ['weights', 'timing', 'zone', 'money']
const OF_USE: ReadonlySet<BudgetTopic> = new Set(['timing', 'money'])

interface BudgetPeekProps {
  rule: AnyBudget
  settings: BudgetSettings
  topics?: readonly BudgetTopic[]
  plan?: boolean
  children: ReactNode
}

export function BudgetPeek({ rule, settings, topics = ALL_TOPICS, plan, children }: BudgetPeekProps) {
  const { t } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords('admin')
  const besideCalls = useHasFeature('ledger')
  const rates = ratesOf(settings, rule)
  const isMoney = rule.metric === 'list_cost'
  const money = useMoneyNotes(isMoney ? rates : inCurrency(null), 'member', plan)
  const zone = settings.timezone
  const notes: Record<BudgetTopic, readonly ReactNode[]> = {
    weights: rule.metric === 'tokens' ? [words.weights(settings.token_weights), ...(besideCalls ? [t('weights.apart')] : [])] : [],
    timing: besideCalls ? [t('use.timing')] : [],
    zone: isByCalendar(rule) ? [zone === 'Local' ? t('use.localZone') : t('use.zone', { zone })] : [],
    money,
  }
  const used = words.amount(rule.used, rule.metric, rates)
  const amounts = [
    { name: t('use.used'), value: rule.estimated > 0 ? `≈ ${used}` : used },
    { name: t('use.cap'), value: words.amount(rule.cap, rule.metric, rates) },
  ]
  return (
    <FigurePeek
      title={topics.every((topic) => topic === 'zone') ? words.resets(rule) : words.limit(rule)}
      rows={topics.some((topic) => OF_USE.has(topic)) ? amounts : []}
      notes={ALL_TOPICS.filter((topic) => topics.includes(topic)).flatMap((topic) => notes[topic])}
    >
      {children}
    </FigurePeek>
  )
}

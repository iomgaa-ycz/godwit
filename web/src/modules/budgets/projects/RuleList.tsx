import { ChevronDown, ChevronUp } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import { AppLinkTo } from '../../../components/ui/app-link'
import { Button } from '../../../components/ui/button'
import type { Budget, BudgetsAnswer } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { budgetsLink } from '../../../lib/links'
import { BudgetFacts, BudgetMeter, BudgetStatus } from '../shared/Meter'
import { stateOf, type BudgetState } from '../shared/rules'
import { useBudgetWords, type BudgetWords, type KeyNames } from '../shared/words'
import { NS_BUDGETS_PROJECTS } from './i18n'
import './rules.css'

const SHOWN = 4
const URGENCY: readonly BudgetState[] = ['broken', 'full', 'over', 'near', 'almost', 'backfilling', 'counting', 'watching', 'expired', 'gone']
const urgencyOf = (rule: Budget): number => URGENCY.indexOf(stateOf(rule))

interface RuleItemProps {
  rule: Budget
  answer: BudgetsAnswer
  words: BudgetWords
  from: string | null
  plan?: boolean
}

function RuleItem({ rule, answer, words, from, plan }: RuleItemProps) {
  const said = words.said(rule, answer.unpriced)
  return (
    <li className="brule">
      <div className="brule__head">
        <AppLinkTo link={budgetsLink({ rule: rule.id })} className="num-link emph brule__name">
          {words.scope(rule)} · {words.models(rule)}
        </AppLinkTo>
        {stateOf(rule) === 'counting' ? null : <BudgetStatus rule={rule} />}
      </div>
      <p className="brule__sub">{[words.limit(rule), words.managed(rule), ...(from === null ? [] : [from])].join(' · ')}</p>
      <BudgetMeter rule={rule} settings={answer} audience="admin" plan={plan} />
      <BudgetFacts rule={rule} settings={answer} audience="admin" />
      {said.length > 0 ? (
        <ul className="brule__said">
          {said.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      ) : null}
    </li>
  )
}

const MoneyItem = (props: RuleItemProps) => <RuleItem {...props} plan={useMayIncludePlans()} />

interface RuleListProps {
  rules: readonly Budget[]
  answer: BudgetsAnswer
  keyNames?: KeyNames
  fromOf?: (rule: Budget) => string | null
}

export function RuleList({ rules, answer, keyNames, fromOf }: RuleListProps) {
  const { t, i18n } = useTranslation(NS_BUDGETS_PROJECTS)
  const words = useBudgetWords('admin', keyNames)
  const [all, setAll] = useState(false)
  if (rules.length === 0) return null
  const sorted = [...rules].sort((a, b) => urgencyOf(a) - urgencyOf(b))
  const shown = all ? sorted : sorted.slice(0, SHOWN)
  const more = rules.length - SHOWN
  return (
    <div className="brules">
      <ul className="brules__list">
        {shown.map((rule) => {
          const Item = rule.metric === 'list_cost' ? MoneyItem : RuleItem
          return <Item key={rule.id} rule={rule} answer={answer} words={words} from={fromOf?.(rule) ?? null} />
        })}
      </ul>
      {more > 0 ? (
        <Button variant="tertiary" size="xs" className="brules__more" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? <ChevronUp size={14} strokeWidth={2} aria-hidden="true" /> : <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />}
          {all ? t('less') : t('more', { count: more, n: fmtInt(more, i18n.language) })}
        </Button>
      ) : null}
    </div>
  )
}

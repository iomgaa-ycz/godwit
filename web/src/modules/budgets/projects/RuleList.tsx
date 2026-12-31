import { ChevronDown, ChevronUp } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import { AppLinkTo } from '../../../components/ui/app-link'
import { Button } from '../../../components/ui/button'
import type { Budget, BudgetsAnswer } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { budgetsLink } from '../../../lib/links'
import { BudgetFootnotes } from '../shared/Footnotes'
import { BudgetFacts, BudgetMeter, BudgetStatus } from '../shared/Meter'
import { BudgetMoneyNote } from '../shared/MoneyNote'
import { stateOf, type BudgetState } from '../shared/rules'
import { useBudgetWords, type BudgetWords, type KeyNames } from '../shared/words'
import { NS_BUDGETS_PROJECTS } from './i18n'
import './rules.css'

const SHOWN = 4
const URGENCY: readonly BudgetState[] = ['broken', 'full', 'over', 'near', 'almost', 'backfilling', 'counting', 'watching', 'expired', 'gone']
const urgencyOf = (rule: Budget): number => URGENCY.indexOf(stateOf(rule))

function RuleItem({ rule, answer, words, from }: { rule: Budget; answer: BudgetsAnswer; words: BudgetWords; from: string | null }) {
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
      <BudgetMeter rule={rule} settings={answer} audience="admin" />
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

function MoneyNote({ rules, answer, isRated }: Pick<RuleListProps, 'rules' | 'answer' | 'isRated'>) {
  return <BudgetMoneyNote rules={rules} rates={answer} plan={useMayIncludePlans()} isRated={isRated} />
}

export interface RuleListProps {
  rules: readonly Budget[]
  answer: BudgetsAnswer
  besideCalls: boolean
  isRated?: boolean
  keyNames?: KeyNames
  fromOf?: (rule: Budget) => string | null
}

export function RuleList({ rules, answer, besideCalls, isRated, keyNames, fromOf }: RuleListProps) {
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
        {shown.map((rule) => (
          <RuleItem key={rule.id} rule={rule} answer={answer} words={words} from={fromOf?.(rule) ?? null} />
        ))}
      </ul>
      {more > 0 ? (
        <Button variant="tertiary" size="xs" className="brules__more" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? <ChevronUp size={14} strokeWidth={2} aria-hidden="true" /> : <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />}
          {all ? t('less') : t('more', { count: more, n: fmtInt(more, i18n.language) })}
        </Button>
      ) : null}
      {shown.some((r) => r.metric === 'list_cost') ? <MoneyNote rules={shown} answer={answer} isRated={isRated} /> : null}
      <BudgetFootnotes rules={shown} settings={answer} besideCalls={besideCalls} />
    </div>
  )
}

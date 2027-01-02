import { useTranslation } from 'react-i18next'
import { Bar } from '../../../components/data/QuotaMeter'
import { Badge, type BadgeTone } from '../../../components/ui/badge'
import { snapshotNow } from '../../../data'
import { fmtDayTime, fmtShare } from '../../../lib/format'
import { BudgetPeek } from './BudgetPeek'
import './budgets.css'
import { NS_BUDGETS } from './i18n'
import { ratesOf, shareOf, stateOf, toneOf, type AnyBudget, type Audience, type BudgetSettings, type BudgetState } from './rules'
import { useBudgetWords } from './words'

interface MeterProps {
  rule: AnyBudget
  settings: BudgetSettings
  audience: Audience
}

export function BudgetMeter({ rule, settings, audience, plan }: MeterProps & { plan?: boolean }) {
  const { t } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords(audience)
  const rates = ratesOf(settings, rule)
  const used = words.figure(rule.used, rule.metric, rates)
  return (
    <div className="bmeter">
      <div className="bmeter__head">
        <span className="bmeter__used">
          <BudgetPeek rule={rule} settings={settings} plan={plan}>
            <span className="tnum">{t('use.of', { used: rule.estimated > 0 ? `≈ ${used}` : used, cap: words.amount(rule.cap, rule.metric, rates) })}</span>
          </BudgetPeek>
        </span>
        <span className="bmeter__share tnum">{t('use.label', { share: fmtShare(shareOf(rule)) })}</span>
      </div>
      <Bar value={shareOf(rule)} tone={toneOf(rule)} />
    </div>
  )
}

export function BudgetFacts({ rule, settings, audience }: MeterProps) {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords(audience)
  const rates = ratesOf(settings, rule)
  const low = 'unpriced_attempts' in rule ? rule.unpriced_attempts : 0
  const facts = [
    words.resets(rule),
    ...(rule.reserved > 0 ? [t('use.reserved', { amount: words.amount(rule.reserved, rule.metric, rates) })] : []),
    ...(rule.estimated > 0 ? [t('use.estimated', { amount: words.amount(rule.estimated, rule.metric, rates) })] : []),
    ...(low > 0 ? [t('use.low', { count: low, n: low })] : []),
    ...(rule.cycle === 'total' || Date.parse(rule.counted_since) > Date.parse(rule.cycle_start) ? [t('use.since', { time: fmtDayTime(Date.parse(rule.counted_since), snapshotNow(), i18n.language) })] : []),
  ]
  return (
    <ul className="bfacts tnum">
      {facts.map((fact) => (
        <li key={fact}>{fact}</li>
      ))}
    </ul>
  )
}

const TONES: Record<BudgetState, BadgeTone> = { gone: 'gray', expired: 'gray', broken: 'amber', full: 'amber', over: 'amber', near: 'amber', almost: 'amber', backfilling: 'gray', counting: 'gray', watching: 'gray' }

export function BudgetStatus({ rule }: { rule: AnyBudget }) {
  const { t } = useTranslation(NS_BUDGETS)
  const state = stateOf(rule)
  return <Badge tone={TONES[state]}>{t(`state.${state}`)}</Badge>
}

import { useTranslation } from 'react-i18next'
import type { CallsStatsView } from '../../../data/contract'
import type { ProjectMetricsSlotProps } from '../../../runtime'
import { exactForAttempts, totalSpend } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { useMayIncludePlans } from '../../../components/money/plans'
import { RateNote } from '../../../components/money/RateNote'
import { Spend, SpendGaps } from '../shared/Spend'
import { NS_PRICING_PROJECTS } from './i18n'

export function ProjectSpend({ project, stats }: ProjectMetricsSlotProps) {
  const { t } = useTranslation(NS_PRICING_PROJECTS)
  const { t: tPricing } = useTranslation(NS_PRICING)
  if (stats === undefined) return null
  const { total } = stats
  const spend = totalSpend(total)
  const isWord = spend?.kind === 'word'
  return (
    <div className="proj-kpi">
      <span className="proj-kpi__label">{tPricing('spend')}</span>
      <div className="proj-kpi__val-row">
        <span className={isWord ? 'text-[20px] leading-[44px]' : 'display-40'}>
          <Spend amount={spend} rates={stats} lead />
        </span>
      </div>
      {spend === null || isWord ? null : (
        <span className="proj-kpi__sub">
          {t('blocked')} <Spend amount={exactForAttempts(totalSpend(total, 'blocked_cost_micros'), total.blocked_failures)} rates={stats} />
        </span>
      )}
      <span className="proj-kpi__sub flex flex-col items-start gap-0.5">
        <SpendGaps audience="admin" counts={total} search={{ project }} />
      </span>
    </div>
  )
}

export function ProjectSpendFoot({ stats }: { stats: CallsStatsView }) {
  return <RateNote rates={stats} audience="admin" plan={useMayIncludePlans()} />
}

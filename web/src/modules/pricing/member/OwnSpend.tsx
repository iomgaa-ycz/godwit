import { useTranslation } from 'react-i18next'
import { SummaryRow } from '../../../components/blocks/SummaryRow'
import { Na } from '../../../components/ui/page'
import type { MyCallsStatsAnswer } from '../../../data'
import type { Search } from '../../../lib/links'
import { useHasFeature, type MyCallAttemptSlotProps, type MyCallSlotProps, type MyHomeMetricsSlotProps, type MyProjectMetricsSlotProps } from '../../../runtime'
import { attemptListSpend, callListSpend, totalListSpend } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { RateNote } from '../../../components/money/RateNote'
import { Spend, SpendGaps } from '../shared/Spend'
import { NS_PRICING_MEMBER } from './i18n'

export function ListSpendLabel() {
  const { t } = useTranslation(NS_PRICING)
  return <>{t('listSpend')}</>
}

export function OwnSpendFoot({ stats, search }: { stats: MyCallsStatsAnswer; search: Search }) {
  const { total } = stats
  return (
    <>
      {total.list_unpriced_calls || total.cost_missing_calls ? (
        <p className="pricing-note">
          <SpendGaps audience="member" counts={total} search={search} />
        </p>
      ) : null}
      {totalListSpend(total)?.kind === 'known' ? <RateNote rates={stats} audience="member" /> : null}
    </>
  )
}

export function HomeSpend({ stats }: MyHomeMetricsSlotProps) {
  const { t } = useTranslation(NS_PRICING_MEMBER)
  if (!useHasFeature('ledger')) return null
  return (
    <div>
      <dt>{t('weekSpend')}</dt>
      <dd>{stats ? <Spend amount={totalListSpend(stats.total)} rates={stats} /> : <Na />}</dd>
    </div>
  )
}

export function ProjectSpend({ stats }: MyProjectMetricsSlotProps) {
  if (stats === undefined) return null
  const amount = totalListSpend(stats.total)
  return (
    <div className="my-kpi">
      <span className="my-kpi__label">
        <ListSpendLabel />
      </span>
      <span className={amount?.kind === 'word' ? 'my-note' : 'display-40'}>
        <Spend amount={amount} rates={stats} lead />
      </span>
    </div>
  )
}

export function CallSpend({ call }: MyCallSlotProps) {
  const amount = callListSpend(call)
  if (amount === null) return null
  return (
    <>
      <SummaryRow items={[{ label: <ListSpendLabel />, value: <Spend amount={amount} rates={call} precision="call" /> }]} />
      {amount.kind === 'known' ? <RateNote rates={call} audience="member" /> : null}
    </>
  )
}

export function AttemptSpend({ call, record }: MyCallAttemptSlotProps) {
  if (call.list_unpriced === null) return null
  return (
    <span className="my-tl__sub">
      <ListSpendLabel />
      <Spend amount={attemptListSpend(call, record)} rates={call} precision="call" />
    </span>
  )
}

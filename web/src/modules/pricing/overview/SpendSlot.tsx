import { useTranslation } from 'react-i18next'
import { DataState } from '../../../components/blocks/DataState'
import { Na } from '../../../components/ui/page'
import { snapshotNow, useCallsStats } from '../../../data'
import { toStatsQuery, type CallsStatsView } from '../../../data/contract'
import { emptyWindow, requestWindow, type WindowKeys } from '../../../data/views/window'
import type { OverviewSlotProps } from '../../../runtime'
import { exactForAttempts, totalSpend, type SpendField } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { useMayIncludePlans } from '../../../components/money/plans'
import { RateNote } from '../../../components/money/RateNote'
import { Spend, SpendGaps } from '../shared/Spend'
import { NS_PRICING_OVERVIEW } from './i18n'
import './overview.css'

function Figure({ label, stats, field }: { label: string; stats: CallsStatsView | undefined; field: SpendField }) {
  const raw = stats && !emptyWindow(stats.window) ? totalSpend(stats.total, field) : null
  const amount = stats && field === 'blocked_cost_micros' ? exactForAttempts(raw, stats.total.blocked_failures) : raw
  const zero = amount?.kind === 'known' && amount.micros === 0 && !amount.atLeast
  return (
    <div className="spend-now__item">
      <dt>{label}</dt>
      <dd className={zero ? 'is-zero' : undefined}>{stats ? <Spend amount={amount} rates={stats} lead /> : <Na />}</dd>
    </div>
  )
}

export function OverviewSpendSlot({ windowSearch }: OverviewSlotProps) {
  const { t } = useTranslation(NS_PRICING)
  const { t: to } = useTranslation(NS_PRICING_OVERVIEW)
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const query = useCallsStats(toStatsQuery({ dimension: 'project', ...(w.ok ? w.params : {}) }), { enabled: w.ok })
  const plan = useMayIncludePlans()
  const stats = query.data
  return (
    <section className="spend-now" aria-label={t('spend')}>
      <div className="spend-now__row">
        <dl className="spend-now__figures">
          <Figure label={t('spend')} stats={stats} field="cost_micros" />
          <Figure label={to('blocked')} stats={stats} field="blocked_cost_micros" />
        </dl>
        {stats ? (
          <p className="spend-now__gaps">
            <SpendGaps audience="admin" counts={stats.total} />
          </p>
        ) : null}
      </div>
      {query.isError ? <DataState query={query} /> : null}
      {stats ? <RateNote rates={stats} audience="admin" plan={plan} /> : null}
    </section>
  )
}

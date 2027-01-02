import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import { Na } from '../../../components/ui/page'
import { snapshotNow, useCallsStats } from '../../../data'
import { toStatsQuery } from '../../../data/contract'
import { emptyWindow, requestWindow, type WindowKeys } from '../../../data/views/window'
import { fmtInt } from '../../../lib/format'
import type { OverviewSlotProps } from '../../../runtime'
import { exactForAttempts, totalSpend } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { Spend } from '../shared/Spend'
import { SpendPeek } from '../shared/SpendPeek'
import { NS_PRICING_OVERVIEW } from './i18n'

function PricedCalls({ params }: { params: Record<string, string> }) {
  const { i18n } = useTranslation()
  const calls = useCallsStats(toStatsQuery({ pricing_status: 'priced', ...params })).data?.total.calls
  return <span className="tnum">{calls === undefined ? <Na /> : fmtInt(calls, i18n.language)}</span>
}

export function OverviewSpendSlot({ windowSearch }: OverviewSlotProps) {
  const { t } = useTranslation(NS_PRICING)
  const { t: to } = useTranslation(NS_PRICING_OVERVIEW)
  const w = requestWindow(windowSearch as WindowKeys, snapshotNow())
  const params = w.ok ? w.params : {}
  const { data } = useCallsStats(toStatsQuery({ dimension: 'project', ...params }), { enabled: w.ok })
  const plan = useMayIncludePlans()
  const stats = data && !emptyWindow(data.window) ? data : undefined
  const spent = stats ? totalSpend(stats.total) : null
  const rows = stats
    ? [
        { name: t('total'), value: <Spend amount={spent} rates={stats} /> },
        { name: to('blocked'), value: <Spend amount={exactForAttempts(totalSpend(stats.total, 'blocked_cost_micros'), stats.total.blocked_failures)} rates={stats} /> },
        { name: t('priced'), value: <PricedCalls params={params} /> },
      ]
    : []
  return (
    <div className="ov-kpi" role="group" aria-label={t('spend')}>
      <span className="ov-kpi__label">{t('spend')}</span>
      <div className="ov-kpi__val-row">
        <span className="display-40">
          {stats ? (
            <SpendPeek title={t('spend')} rates={stats} audience="admin" plan={plan} rows={rows} gaps={{ counts: stats.total }}>
              <Spend amount={spent} rates={stats} precision="headline" />
            </SpendPeek>
          ) : (
            <Na />
          )}
        </span>
      </div>
    </div>
  )
}

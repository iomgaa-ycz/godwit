import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import type { RateFields, StatsMetrics } from '../../../data'
import { fmtInt } from '../../../lib/format'
import type { Search } from '../../../lib/links'
import { totalListSpend, totalSpend } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { gapsIn, Spend } from '../shared/Spend'
import { SpendPeek } from '../shared/SpendPeek'

interface TotalPeekProps {
  title: string
  total: StatsMetrics
  rates: RateFields
  search: Search
  account?: string
  children: ReactNode
}

export function TotalPeek({ title, total, rates, search, account, children }: TotalPeekProps) {
  const { t, i18n } = useTranslation(NS_PRICING)
  const plan = useMayIncludePlans(account === undefined ? undefined : [account])
  const spent = totalSpend(total)
  if (spent?.kind !== 'known' && gapsIn('admin', total).length === 0) return <>{children}</>
  const rows = [
    { name: t('spend'), value: <Spend amount={spent} rates={rates} /> },
    { name: t('listSpend'), value: <Spend amount={totalListSpend(total)} rates={rates} /> },
    ...(account === undefined ? [] : [{ name: t('priced'), value: fmtInt(total.calls - (total.unpriced_calls ?? 0) - (total.cost_missing_calls ?? 0), i18n.language) }]),
  ]
  return (
    <SpendPeek title={title} rates={rates} audience="admin" plan={plan} rows={rows} gaps={{ counts: total, search }}>
      {children}
    </SpendPeek>
  )
}

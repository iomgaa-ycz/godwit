import { useTranslation } from 'react-i18next'
import { SummaryRow } from '../../../components/blocks/SummaryRow'
import { Na } from '../../../components/ui/page'
import type { MyCallsStatsAnswer, RateFields } from '../../../data'
import type { Search } from '../../../lib/links'
import { useHasFeature, type MyCallAttemptSlotProps, type MyCallSlotProps, type MyHomeMetricsSlotProps, type MyProjectMetricsSlotProps } from '../../../runtime'
import { attemptListSpend, callListSpend, totalListSpend, type Amount } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { gapsIn, Spend, SpendCell } from '../shared/Spend'
import { SpendPeek } from '../shared/SpendPeek'
import { NS_PRICING_MEMBER } from './i18n'

function ListSpendLabel() {
  const { t } = useTranslation(NS_PRICING)
  return <>{t('listSpend')}</>
}

export function ListSpendHead({ rates }: { rates: RateFields }) {
  const { t } = useTranslation(NS_PRICING)
  return (
    <SpendPeek title={t('listSpend')} rates={rates} audience="member">
      {t('listSpend')}
    </SpendPeek>
  )
}

export function ListSpendCell({ amount, rates }: { amount: Amount | null; rates: RateFields }) {
  const isLong = amount?.kind === 'word' || amount?.atLeast
  return (
    <span className={isLong ? 'max-md:whitespace-normal max-md:*:inline-block' : undefined}>
      <SpendCell label="listSpend" amount={amount} rates={rates} />
    </span>
  )
}

function OwnTotal({ title, stats, search, lead = false }: { title: string; stats: MyCallsStatsAnswer; search: Search; lead?: boolean }) {
  const { total } = stats
  const amount = totalListSpend(total)
  const figure = <Spend amount={amount} rates={stats} lead={lead} />
  if (amount?.kind !== 'known' && gapsIn('member', total).length === 0) return figure
  return (
    <SpendPeek title={title} rates={stats} audience="member" gaps={{ counts: total, search }}>
      {figure}
    </SpendPeek>
  )
}

export function HomeSpend({ stats }: MyHomeMetricsSlotProps) {
  const { t } = useTranslation(NS_PRICING_MEMBER)
  if (!useHasFeature('ledger')) return null
  return (
    <div>
      <dt>{t('weekSpend')}</dt>
      <dd>{stats ? <OwnTotal title={t('weekSpend')} stats={stats} search={{ period: '7d' }} /> : <Na />}</dd>
    </div>
  )
}

export function ProjectSpend({ project, stats }: MyProjectMetricsSlotProps) {
  const { t } = useTranslation(NS_PRICING)
  if (stats === undefined) return null
  return (
    <div className="my-kpi">
      <span className="my-kpi__label">{t('listSpend')}</span>
      <span className={totalListSpend(stats.total)?.kind === 'word' ? 'my-note' : 'display-40'}>
        <OwnTotal title={t('listSpend')} stats={stats} search={{ project }} lead />
      </span>
    </div>
  )
}

export function CallSpend({ call }: MyCallSlotProps) {
  const { t } = useTranslation(NS_PRICING)
  const amount = callListSpend(call)
  if (amount === null) return null
  const figure = <Spend amount={amount} rates={call} precision="call" />
  const value =
    amount.kind === 'known' ? (
      <SpendPeek title={t('listSpend')} rates={call} audience="member">
        {figure}
      </SpendPeek>
    ) : (
      figure
    )
  return <SummaryRow items={[{ label: t('listSpend'), value }]} />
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

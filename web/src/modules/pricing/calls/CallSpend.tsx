import { useTranslation } from 'react-i18next'
import { DescList, Na } from '../../../components/ui/page'
import { Panel } from '../../../components/ui/panel'
import type { CallSlotProps } from '../../../runtime'
import { callListSpend, callSpend, exactForAttempts, type Amount } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { useMayIncludePlans } from '../../../components/money/plans'
import { Spend } from '../shared/Spend'
import { SpendPeek } from '../shared/SpendPeek'
import { NS_PRICING_CALLS } from './i18n'

export function CallSpend({ call }: CallSlotProps) {
  const { t } = useTranslation(NS_PRICING_CALLS)
  const { t: tPricing } = useTranslation(NS_PRICING)
  const used = [call.account, ...(call.attempt_records ?? []).map((r) => r.account)].filter((a) => a !== null)
  const plan = useMayIncludePlans([...new Set(used)])
  if (call.ended_at === null || call.currency === null) return null
  const status = call.pricing_status
  const hasAmounts = status === 'priced' || status === 'unpriced'
  const spend = (amount: Amount | null) => <Spend amount={amount} rates={call} precision="call" />
  const total = spend(callSpend(call))
  return (
    <Panel title={tPricing('spend')}>
      <DescList
        columns={3}
        items={[
          {
            label: t('total'),
            value: hasAmounts ? (
              <SpendPeek title={tPricing('spend')} rates={call} audience="admin" plan={plan}>
                {total}
              </SpendPeek>
            ) : (
              total
            ),
          },
          ...(hasAmounts
            ? [
                { label: tPricing('listSpend'), value: spend(callListSpend(call)) },
                { label: t('failed'), value: spend(exactForAttempts(callSpend(call, 'failed_cost_micros'), call.failed_attempts)) },
                { label: t('blocked'), value: spend(exactForAttempts(callSpend(call, 'blocked_cost_micros'), call.blocked_failures)) },
              ]
            : []),
          { label: t('status'), value: <span className={status === 'unpriced' ? 'tone-bad' : undefined}>{t(`statusOf.${status ?? 'none'}`)}</span> },
          { label: t('version'), value: call.price_version ?? <Na />, mono: call.price_version !== null },
        ]}
      />
    </Panel>
  )
}

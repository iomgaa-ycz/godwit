import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { CallAttemptSlotProps } from '../../../runtime'
import { attemptListSpend, attemptSpend } from '../shared/amount'
import { NS_PRICING } from '../shared/i18n'
import { Spend } from '../shared/Spend'
import { NS_PRICING_CALLS } from './i18n'
import { sameAmount } from './parts'

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex gap-1.5">
      <dt>{label}</dt>
      <dd className="text-ink">{children}</dd>
    </div>
  )
}

export function AttemptSpend({ call, record }: CallAttemptSlotProps) {
  const { t } = useTranslation(NS_PRICING_CALLS)
  const { t: tPricing } = useTranslation(NS_PRICING)
  if (call.currency === null || call.pricing_status === null || call.pricing_status === 'exempt') return null
  const spend = attemptSpend(call, record)
  const list = attemptListSpend(call, record)
  return (
    <dl className="flex flex-wrap gap-x-5 gap-y-1 text-[12px] leading-4 text-ink-muted">
      <Fact label={tPricing('spend')}>
        <Spend amount={spend} rates={call} precision="call" />
      </Fact>
      {sameAmount(spend, list) ? null : (
        <Fact label={tPricing('listSpend')}>
          <Spend amount={list} rates={call} precision="call" />
        </Fact>
      )}
      {record.price_source === null ? null : <Fact label={t('source')}>{tPricing(`source.${record.price_source}`)}</Fact>}
    </dl>
  )
}

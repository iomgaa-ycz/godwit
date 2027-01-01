import { useTranslation } from 'react-i18next'
import type { Precision } from '../../../components/money/amount'
import { Money } from '../../../components/money/Money'
import { AppLinkTo } from '../../../components/ui/app-link'
import { Na } from '../../../components/ui/page'
import type { RateFields } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { myPricingGapLink, pricingGapLink, type PricingGap, type Search } from '../../../lib/links'
import { useNarrow } from '../../../lib/narrow'
import type { Amount } from './amount'
import { NS_PRICING } from './i18n'

export function Spend({ amount, rates, precision = 'total', lead = false }: { amount: Amount | null; rates: RateFields; precision?: Precision; lead?: boolean }) {
  const { t } = useTranslation(NS_PRICING)
  if (amount === null || rates.currency === null) return <Na />
  if (amount.kind === 'word') return <span className={amount.word === 'unpriced' ? 'tone-bad' : 'muted'}>{t(amount.word)}</span>
  return <Money amount={amount} rates={rates} precision={precision} lead={lead} />
}

export function SpendCell({ label, amount, rates }: { label: 'spend' | 'listSpend'; amount: Amount | null; rates: RateFields }) {
  const { t } = useTranslation(NS_PRICING)
  return (
    <>
      {useNarrow() ? `${t(label)} ` : null}
      <Spend amount={amount} rates={rates} precision="call" />
    </>
  )
}

const GAPS: Record<'admin' | 'member', readonly PricingGap[]> = {
  admin: ['unpriced_calls', 'cost_missing_calls'],
  member: ['list_unpriced_calls', 'cost_missing_calls'],
}

export interface Gaps {
  counts: Readonly<Partial<Record<PricingGap, number | null>>>
  search?: Search
}

export const gapsIn = (audience: 'admin' | 'member', counts: Gaps['counts']): { gap: PricingGap; n: number }[] =>
  GAPS[audience].flatMap((gap) => {
    const n = counts[gap]
    return n ? [{ gap, n }] : []
  })

export function GapLink({ gap, n, audience, search, apart = false }: { gap: PricingGap; n: number; audience: 'admin' | 'member'; search?: Search; apart?: boolean }) {
  const { t, i18n } = useTranslation(NS_PRICING)
  const isMissing = gap === 'cost_missing_calls'
  return (
    <AppLinkTo link={audience === 'member' && gap !== 'unpriced_calls' ? myPricingGapLink(gap, search) : pricingGapLink(gap, search)} className={isMissing ? 'link tnum' : 'link tnum tone-bad'}>
      {t(`gap.${isMissing && apart ? 'missing_apart' : gap}`, { count: n, n: fmtInt(n, i18n.language) })}
    </AppLinkTo>
  )
}

export function SpendGaps({ audience, counts, search }: Gaps & { audience: 'admin' | 'member' }) {
  return (
    <>
      {gapsIn(audience, counts).map(({ gap, n }) => (
        <GapLink key={gap} gap={gap} n={n} audience={audience} search={search} />
      ))}
    </>
  )
}

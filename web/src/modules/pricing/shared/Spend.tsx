import { Trans, useTranslation } from 'react-i18next'
import { AppLinkTo } from '../../../components/ui/app-link'
import { Na } from '../../../components/ui/page'
import type { RateFields } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { myPricingGapLink, pricingGapLink, type PricingGap, type Search } from '../../../lib/links'
import { useNarrow } from '../../../lib/narrow'
import { moneyText, shownIn, type Amount, type Precision } from './amount'
import { NS_PRICING } from './i18n'
import './pricing.css'

export function Spend({ amount, rates, precision = 'total', lead = false }: { amount: Amount | null; rates: RateFields; precision?: Precision; lead?: boolean }) {
  const { t, i18n } = useTranslation(NS_PRICING)
  const shown = shownIn(rates)
  if (amount === null || shown === null) return <Na />
  if (amount.kind === 'word') return <span className={amount.word === 'unpriced' ? 'tone-bad' : 'muted'}>{t(amount.word)}</span>
  const { text, sign } = moneyText(amount, shown, i18n.language, precision)
  return (
    <span className={lead ? 'spend-lead' : 'tnum'}>
      {sign === 'exact' ? text : <Trans t={t} i18nKey={sign} values={{ amount: text }} components={{ q: <span className="spend-bound" /> }} />}
    </span>
  )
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

export function SpendGaps({ audience, counts, search }: { audience: 'admin' | 'member'; counts: Readonly<Partial<Record<PricingGap, number | null>>>; search?: Search }) {
  const { t, i18n } = useTranslation(NS_PRICING)
  const linkOf = (gap: PricingGap) => (audience === 'member' && gap !== 'unpriced_calls' ? myPricingGapLink(gap, search) : pricingGapLink(gap, search))
  return (
    <>
      {GAPS[audience].flatMap((gap) => {
        const n = counts[gap]
        return n
          ? [
              <AppLinkTo key={gap} link={linkOf(gap)} className={gap === 'cost_missing_calls' ? 'link tnum' : 'link tnum tone-bad'}>
                {t(`gap.${gap}`, { count: n, n: fmtInt(n, i18n.language) })}
              </AppLinkTo>,
            ]
          : []
      })}
    </>
  )
}

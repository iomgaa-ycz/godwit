import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import type { PricingRate, RateFields } from '../../../data'
import { shownIn } from './amount'
import { NS_PRICING } from './i18n'
import './pricing.css'

export const ECB_RATES_URL = 'https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html'

type RateSource = RateFields['display_rate_source'] | PricingRate['rate_source']

export function RateAttribution({ sources }: { sources: readonly RateSource[] }) {
  const { t } = useTranslation(NS_PRICING)
  if (!sources.some((s) => s === 'live' || s === 'builtin')) return null
  return (
    <span>
      <Trans t={t} i18nKey="note.ecb" components={{ a: <a className="link" href={ECB_RATES_URL} target="_blank" rel="noopener noreferrer" /> }} />
    </span>
  )
}

export function rateDay(at: string, lang: string): string {
  const day = new Date(at)
  if (lang.startsWith('zh')) return `${day.getUTCFullYear()} 年 ${day.getUTCMonth() + 1} 月 ${day.getUTCDate()} 日`
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeZone: 'UTC' }).format(day)
}

function useRateWords(rates: RateFields): string[] {
  const { t, i18n } = useTranslation(NS_PRICING)
  if (!shownIn(rates)?.converted) return []
  const stale = rates.display_rate_stale ? [t('note.stale')] : []
  if (rates.display_rate_source === 'config') return [t('note.fixed'), ...stale]
  const values = {
    from: rates.currency,
    to: rates.display_currency,
    rate: new Intl.NumberFormat(i18n.language, { maximumSignificantDigits: 5 }).format(Number(rates.display_rate)),
  }
  const at = rates.display_rate_at
  return [at === null ? t('note.rateUndated', values) : t('note.rate', { ...values, date: rateDay(at, i18n.language) }), ...stale]
}

export function RateNote({ rates, audience, plan = false }: { rates: RateFields; audience: 'admin' | 'member'; plan?: boolean }) {
  const { t } = useTranslation(NS_PRICING)
  const converted = shownIn(rates)?.converted ?? false
  const words = useRateWords(rates)
  if (rates.currency === null) return null
  const parts: ReactNode[] = [t(`note.${audience}`), ...(plan && audience === 'admin' ? [t('note.plan')] : []), ...words]
  return (
    <p className="pricing-note">
      {parts.map((part, i) => (
        <span key={i}>{part}</span>
      ))}
      {converted ? <RateAttribution sources={[rates.display_rate_source]} /> : null}
    </p>
  )
}

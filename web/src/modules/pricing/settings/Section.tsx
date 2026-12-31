import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { When } from '../../../components/data/names'
import { Joined } from '../../../components/ui/joined'
import { Note } from '../../../components/ui/note'
import { Na } from '../../../components/ui/page'
import { Panel } from '../../../components/ui/panel'
import { usePricing } from '../../../data'
import type { Pricing, PricingRate } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import { shownIn } from '../../../components/money/amount'
import { NS_PRICING } from '../shared/i18n'
import { useMayIncludePlans } from '../../../components/money/plans'
import { rateDay, RateAttribution, RateNote } from '../../../components/money/RateNote'
import { NS_PRICING_SETTINGS } from './i18n'
import { PriceTable } from './PriceTable'
import { UnpricedCard } from './UnpricedCard'
import { unpricedModels } from './unpriced'
import './settings.css'

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="set-row">
      <dt className="set-row__label">{label}</dt>
      <dd className="set-row__value">{children}</dd>
    </div>
  )
}

function At({ at }: { at: string | null }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  return at === null ? <span className="muted">{t('never')}</span> : <When t={Date.parse(at)} />
}

function RateLine({ from, to, rate, source, at }: { from: string; to: string; rate: string; source: PricingRate['rate_source']; at: string | null }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  return (
    <span className="price-rate">
      <span className="tnum">{`1 ${from} = ${rate} ${to}`}</span>
      <span className="muted">{t(`source.${source}`)}</span>
      {at === null ? null : <span className="muted tnum">{t('money.updated', { date: rateDay(at, i18n.language) })}</span>}
    </span>
  )
}

function Money({ pricing }: { pricing: Pricing }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const plan = useMayIncludePlans()
  const { currency, display_currency: display, display_rate: rate, display_rate_source: source, conversion_rates: conversions } = pricing
  const creditedInNote = shownIn(pricing)?.converted === true && (source === 'live' || source === 'builtin')
  return (
    <Panel id="pricing-money" title={t('money.title')} flush>
      <dl className="set-rows">
        <Fact label={t('money.currency')}>
          <span className="mono">{currency}</span>
        </Fact>
        <Fact label={t('money.display')}>{display === null ? t('money.displayOff') : <span className="mono">{display}</span>}</Fact>
        <Fact label={t('money.displayRate')}>{display === null || rate === null || source === null ? <Na /> : <RateLine from={currency} to={display} rate={rate} source={source} at={pricing.display_rate_at} />}</Fact>
        <Fact label={t('money.conversion')}>
          {conversions.length === 0 ? (
            <span className="muted">{t('money.conversionNone')}</span>
          ) : (
            <span className="price-rates">
              {conversions.map((c) => (
                <RateLine key={c.currency} from="USD" to={c.currency} rate={c.rate} source={c.rate_source} at={c.rate_at} />
              ))}
            </span>
          )}
        </Fact>
        <Fact label={t('money.failed')}>
          <At at={pricing.fx_last_error_at} />
        </Fact>
      </dl>
      <div className="price-foot">
        <RateNote rates={pricing} audience="admin" plan={plan} />
        {creditedInNote ? null : <RateAttribution sources={[source, ...conversions.map((c) => c.rate_source)]} />}
      </div>
    </Panel>
  )
}

function Catalog({ pricing }: { pricing: Pricing }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  return (
    <Panel id="pricing-catalog" title={t('catalog.title')} flush>
      <dl className="set-rows">
        <Fact label={t('catalog.from')}>
          <span className="mono">models.dev</span>
        </Fact>
        <Fact label={t('catalog.source')}>{t(`source.${pricing.catalog_source}`)}</Fact>
        <Fact label={t('catalog.fetched')}>
          <At at={pricing.catalog_fetched_at} />
        </Fact>
        <Fact label={t('catalog.failed')}>
          <At at={pricing.catalog_last_error_at} />
        </Fact>
      </dl>
      {pricing.catalog_stale ? (
        <div className="price-foot">
          <Note tone="warning" size="sm">
            {t('catalog.stale')}
          </Note>
        </div>
      ) : null}
    </Panel>
  )
}

function CostLog({ log }: { log: Pricing['cost_log'] }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const count = (n: number) => <span className={n > 0 ? 'tnum tone-warn' : 'tnum muted'}>{fmtInt(n, i18n.language)}</span>
  return (
    <Panel id="pricing-log" title={t('log.title')} flush>
      <dl className="set-rows">
        <Fact label={t('log.storage')}>{t(`log.${log.storage}`)}</Fact>
        <Fact label={t('log.errors')}>{count(log.write_errors)}</Fact>
        <Fact label={t('log.dropped')}>{count(log.dropped)}</Fact>
        <Fact label={t('log.failed')}>
          <At at={log.last_error_at} />
        </Fact>
      </dl>
    </Panel>
  )
}

function Tables({ pricing }: { pricing: Pricing }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const bare = unpricedModels(pricing.models)
  return (
    <div className="set-cards">
      {pricing.unmatched_accounts.length > 0 ? (
        <Note tone="warning">
          <Trans t={t} i18nKey="unmatched" components={{ a: <Joined items={pricing.unmatched_accounts.map((id) => <span key={id} className={monoClass(id)}>{id}</span>)} /> }} />
        </Note>
      ) : null}
      {bare.length > 0 ? <UnpricedCard bare={bare} currency={pricing.currency} /> : null}
      <div className="set-pair">
        <Money pricing={pricing} />
        <Catalog pricing={pricing} />
      </div>
      <CostLog log={pricing.cost_log} />
      <Panel
        className="price-table"
        id="pricing-table"
        title={t('table.title')}
        sub={t('table.unit', { currency: pricing.currency })}
        actions={
          <span className="price-version">
            {t('table.version')} <span className="mono">{pricing.price_version}</span>
          </span>
        }
        flush
      >
        <PriceTable pricing={pricing} />
      </Panel>
    </div>
  )
}

export function PricingSection() {
  const { t } = useTranslation(NS_PRICING)
  const { t: ts } = useTranslation(NS_PRICING_SETTINGS)
  const query = usePricing()
  return (
    <section className="set-sec" aria-labelledby="set-pricing">
      <header className="set-sec__head">
        <h2 id="set-pricing" className="set-sec__title">
          {t('section')}
        </h2>
        <p className="set-sec__sub">
          <Trans t={ts} i18nKey="sub" components={{ s: <span className="mono" /> }} />
        </p>
      </header>
      <StaleNote query={query} />
      {query.data ? <Tables pricing={query.data} /> : <DataState query={query} framed />}
    </section>
  )
}

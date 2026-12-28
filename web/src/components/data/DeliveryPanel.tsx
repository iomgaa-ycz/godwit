import * as M from '@radix-ui/react-dropdown-menu'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { fmtInt, fmtShare } from '../../lib/format'
import { callsLink, type Search } from '../../lib/links'
import type { StatsMetrics } from '../../data/contract'
import { REST_OUTCOMES } from '../../data/views/calls'
import { deliveryOf } from '../../data/views/stats'
import { AppLinkTo } from '../ui/app-link'
import { Hint } from '../ui/hint'
import { Menu, MenuContent, MenuLabel, MenuTrigger } from '../ui/menu'
import { Na } from '../ui/page'

export function DeliveryPanel({
  metrics,
  scope = {},
  blockedFailures = 0,
}: {
  metrics: Pick<StatsMetrics, 'calls' | 'segments' | 'outcomes'> | null
  scope?: Search
  blockedFailures?: number
}) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language
  const d = metrics ? deliveryOf(metrics) : null

  const otherOutcomes = metrics
    ? REST_OUTCOMES.map((o) => ({ value: o, label: t(`end.${o}`), count: metrics.outcomes[o] ?? 0 })).filter((o) => o.count > 0)
    : []

  const pct = (n: number) => (d && d.accepted > 0 ? (n / d.accepted) * 100 : 0)

  return (
    <div className="delivery">
      <div className="delivery__head">
        <span className="delivery__label">
          {t('editorial.deliveryRate')}
          {d && d.accepted > 0 ? (
            <Hint text={t('editorial.deliveryNote', { n: fmtInt(d.accepted, lang) })}>
              <span className="delivery__note tnum">({fmtInt(d.accepted, lang)})</span>
            </Hint>
          ) : null}
        </span>
        <div className="delivery__rate display-40">{d === null || d.rate === null ? <Na /> : fmtShare(d.rate)}</div>
      </div>

      <div className="delivery__bar" aria-hidden="true">
        {d && d.accepted > 0 ? (
          <>
            {d.firstTry > 0 ? <span className="delivery__seg delivery__seg--first" style={{ width: `${pct(d.firstTry)}%` }} /> : null}
            {d.recovered > 0 ? <span className="delivery__seg delivery__seg--recovered" style={{ width: `${pct(d.recovered)}%` }} /> : null}
            {d.notRecovered > 0 ? <span className="delivery__seg pat-lost-dots" style={{ width: `${pct(d.notRecovered)}%` }} /> : null}
            {d.other > 0 ? <span className="delivery__seg pat-other-stripe" style={{ width: `${pct(d.other)}%` }} /> : null}
            {d.undetermined > 0 ? <span className="delivery__seg pat-undetermined-stripe" style={{ width: `${pct(d.undetermined)}%` }} /> : null}
          </>
        ) : (
          <span className="delivery__seg delivery__seg--empty" style={{ width: '100%' }} />
        )}
      </div>

      <ul className="delivery__list">
        <li className="delivery__row">
          <AppLinkTo link={callsLink({ ...scope, result: 'first_try' })} className="delivery__row-link">
            <span className="delivery__swatch delivery__seg--first" aria-hidden="true" />
            <span className="delivery__name">{t('result.first_try')}</span>
            <span className="delivery__count tnum">{d ? fmtInt(d.firstTry, lang) : <Na />}</span>
          </AppLinkTo>
        </li>
        <li className="delivery__row">
          <AppLinkTo link={callsLink({ ...scope, result: 'recovered' })} className="delivery__row-link">
            <span className="delivery__swatch delivery__seg--recovered" aria-hidden="true" />
            <span className="delivery__name">
              {t('result.recovered')}
              {blockedFailures > 0 ? <span className="delivery__sub tnum">· {t('home:caught', { count: blockedFailures, n: fmtInt(blockedFailures, lang) })}</span> : null}
            </span>
            <span className="delivery__count tnum">{d ? fmtInt(d.recovered, lang) : <Na />}</span>
          </AppLinkTo>
        </li>
        <li className="delivery__row">
          <AppLinkTo link={callsLink({ ...scope, result: 'not_recovered' })} className="delivery__row-link">
            <span className="delivery__swatch pat-lost-dots" aria-hidden="true" />
            <span className={d && d.notRecovered > 0 ? 'delivery__name tone-bad' : 'delivery__name'}>{t('result.not_recovered')}</span>
            <span className={d && d.notRecovered > 0 ? 'delivery__count tnum tone-bad emph' : 'delivery__count tnum'}>
              {d ? fmtInt(d.notRecovered, lang) : <Na />}
            </span>
          </AppLinkTo>
        </li>
        {d && d.other > 0 ? (
          <li className="delivery__row">
            {otherOutcomes.length > 0 ? (
              <Menu>
                <MenuTrigger asChild>
                  <button type="button" className="delivery__row-link delivery__row-btn">
                    <span className="delivery__swatch pat-other-stripe" aria-hidden="true" />
                    <span className="delivery__name">
                      {t('result.other')}
                      <ChevronDown size={13} strokeWidth={2} className="delivery__chev" aria-hidden="true" />
                    </span>
                    <span className="delivery__count tnum">{fmtInt(d.other, lang)}</span>
                  </button>
                </MenuTrigger>
                <MenuContent align="end">
                  <MenuLabel>{t('result.otherAcceptedHint')}</MenuLabel>
                  {otherOutcomes.map((item) => (
                    <M.Item key={item.value} asChild className="menu__item">
                      <AppLinkTo link={callsLink({ ...scope, outcome: item.value })}>
                        <span>{item.label}</span>
                        <span className="menu__n tnum">{fmtInt(item.count, lang)}</span>
                      </AppLinkTo>
                    </M.Item>
                  ))}
                </MenuContent>
              </Menu>
            ) : (
              <div className="delivery__row-link">
                <span className="delivery__swatch pat-other-stripe" aria-hidden="true" />
                <span className="delivery__name">{t('result.other')}</span>
                <span className="delivery__count tnum">{fmtInt(d.other, lang)}</span>
              </div>
            )}
          </li>
        ) : null}
        {d && d.undetermined > 0 ? (
          <li className="delivery__row">
            <AppLinkTo link={callsLink({ ...scope, result: 'undetermined' })} className="delivery__row-link">
              <span className="delivery__swatch pat-undetermined-stripe" aria-hidden="true" />
              <span className="delivery__name">
                <Hint text={t('hint.undetermined')}>{t('result.undetermined')}</Hint>
              </span>
              <span className="delivery__count tnum">{fmtInt(d.undetermined, lang)}</span>
            </AppLinkTo>
          </li>
        ) : null}
      </ul>
    </div>
  )
}

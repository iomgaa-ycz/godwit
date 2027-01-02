import { Trans, useTranslation } from 'react-i18next'
import { AppLinkTo } from '../../../components/ui/app-link'
import { buttonClass } from '../../../components/ui/button'
import { Joined } from '../../../components/ui/joined'
import { NumLink } from '../../../components/ui/num-link'
import { usePricing } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { unpricedPricesLink } from '../../../lib/links'
import { monoClass } from '../../../lib/mono'
import type { AttentionReport } from '../../../runtime'
import { unpricedModels } from '../settings/unpriced'
import { NS_PRICING_OVERVIEW } from './i18n'

const NAMED = 3
const REREAD_MS = 60_000

export function usePricingAttention(): AttentionReport {
  const { t, i18n } = useTranslation(NS_PRICING_OVERVIEW)
  const query = usePricing({ every: REREAD_MS })
  const bare = query.data ? unpricedModels(query.data.models).map((m) => m.model) : []
  return {
    rows:
      bare.length === 0
        ? []
        : [
            {
              key: 'pricing-unpriced',
              body: (
                <Trans
                  t={t}
                  i18nKey="models"
                  count={bare.length}
                  values={{ n: fmtInt(bare.length, i18n.language) }}
                  components={{ n: <NumLink to={unpricedPricesLink()} emph className="tnum" /> }}
                />
              ),
              sub: (
                <Trans
                  t={t}
                  i18nKey={bare.length > NAMED ? 'subMore' : 'sub'}
                  components={{
                    m: (
                      <Joined
                        items={bare.slice(0, NAMED).map((id) => (
                          <span key={id} className={monoClass(id)}>
                            {id}
                          </span>
                        ))}
                      />
                    ),
                  }}
                />
              ),
              action: (
                <AppLinkTo link={unpricedPricesLink()} className={buttonClass('secondary', 'sm')}>
                  {t('fix')}
                </AppLinkTo>
              ),
            },
          ],
    failures: query.isError ? [{ key: 'pricing', what: t('unread'), query }] : [],
    waiting: !query.isSuccess,
    note: null,
  }
}

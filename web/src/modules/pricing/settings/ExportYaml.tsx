import { Trans, useTranslation } from 'react-i18next'
import { CopyButton } from '../../../components/ui/copy-button'
import { Disclosure } from '../../../components/ui/disclosure'
import { Joined } from '../../../components/ui/joined'
import { Note } from '../../../components/ui/note'
import type { PriceOverride } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import { NS_PRICING_SETTINGS } from './i18n'
import { targetKey } from './prices'
import { isExportable, pricingYaml } from './yaml'

const CODE = { c: <span className="mono" /> }

function LeftOut({ left }: { left: readonly PriceOverride[] }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const names = left.map((o) => {
    const name = [o.account, o.upstream_model].filter((part) => part !== null).join(' / ')
    return (
      <span key={targetKey(o)} className={monoClass(name)}>
        {name}
      </span>
    )
  })
  return (
    <Note tone="warning" size="sm">
      <Trans t={t} i18nKey="yaml.left" components={{ m: <Joined items={names} /> }} />
    </Note>
  )
}

export function ExportYaml({ overrides }: { overrides: readonly PriceOverride[] }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const text = pricingYaml(overrides)
  const left = overrides.filter((o) => !isExportable(o))
  return (
    <Disclosure className="price-yaml" summary={t('yaml.title')} count={overrides.length > 0 ? fmtInt(overrides.length, i18n.language) : null} hint={t('yaml.hint')}>
      {text === null ? (
        <p className="price-yaml__about">{t('yaml.none')}</p>
      ) : (
        <>
          <p className="price-yaml__about">
            <Trans t={t} i18nKey="yaml.about" components={CODE} />
          </p>
          <div className="price-yaml__code">
            <pre className="mono" tabIndex={0} aria-label={t('yaml.title')}>
              {text}
            </pre>
            <CopyButton text={text} label={t('yaml.copy')} />
          </div>
        </>
      )}
      {left.length > 0 ? <LeftOut left={left} /> : null}
    </Disclosure>
  )
}

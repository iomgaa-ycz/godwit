import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { AccountName } from '../../../components/data/names'
import { Badge } from '../../../components/ui/badge'
import { CopyButton } from '../../../components/ui/copy-button'
import { Joined } from '../../../components/ui/joined'
import { Panel } from '../../../components/ui/panel'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import { NS_PRICING_SETTINGS } from './i18n'
import { accountsSnippet, modelsSnippet, type UnpricedModel } from './unpriced'

const CODE = { c: <span className="mono" /> }

function Snippet({ title, note, text, copy }: { title: ReactNode; note: string; text: string; copy: string }) {
  return (
    <div className="price-snip">
      <p className="price-snip__title">{title}</p>
      <p className="price-snip__note">{note}</p>
      <div className="price-snip__code">
        <pre className="mono" tabIndex={0}>
          {text}
        </pre>
        <CopyButton text={text} label={copy} />
      </div>
    </div>
  )
}

export function UnpricedCard({ bare, currency }: { bare: readonly UnpricedModel[]; currency: string }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  return (
    <Panel id="pricing-unpriced" title={t('bare.title')} sub={<Badge tone="red">{fmtInt(bare.length, i18n.language)}</Badge>}>
      <ul className="price-bare">
        {bare.map(({ model, accounts }) => (
          <li key={model}>
            <span className={monoClass(model)}>{model}</span>
            <span className="price-bare__accounts">
              <Joined items={accounts.map((id) => <AccountName key={id} id={id} />)} />
            </span>
          </li>
        ))}
      </ul>
      <p className="price-how">
        <Trans t={t} i18nKey="bare.how" values={{ currency }} components={CODE} />
      </p>
      <div className="price-snips">
        <Snippet title={<Trans t={t} i18nKey="bare.models" components={CODE} />} note={t('bare.modelsNote')} text={modelsSnippet(bare)} copy={t('bare.copyModels')} />
        <Snippet title={<Trans t={t} i18nKey="bare.accounts" components={CODE} />} note={t('bare.accountsNote')} text={accountsSnippet(bare)} copy={t('bare.copyAccounts')} />
      </div>
    </Panel>
  )
}

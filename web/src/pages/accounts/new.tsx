import { useSearch } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { DataState } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { AppLinkTo } from '../../components/ui/app-link'
import { useAccounts, usePresets } from '../../data'
import { entryOf } from '../../data/views/form'
import { plainLink } from '../../lib/links'
import './accounts.css'
import { nextAccountId } from './bits'
import { AccountForm } from './form'
import { NS } from './i18n'
import { PresetGrid } from './presets'

/**
 * `/accounts/new` 添加账号: pick a preset or one of the two custom endpoints,
 * then the short form whose one button is 测试并保存.
 */
export default function AccountNewPage() {
  const { t } = useTranslation(NS)
  const { preset: presetId } = useSearch({ from: '/accounts/new' })
  const presetsQuery = usePresets()
  const accountsQuery = useAccounts()
  const presets = presetsQuery.data?.presets
  const accounts = accountsQuery.data?.accounts
  const crumbs = [{ label: t('nav.accounts'), link: plainLink('/accounts') }, { label: t('add') }]
  const ids = (accounts ?? []).map((a) => a.id)
  const entry = presetId && presets ? entryOf(presetId, presets) : undefined

  let body
  if (!presets) body = <DataState query={presetsQuery} framed />
  else if (!accounts) body = <DataState query={accountsQuery} framed />
  else if (!presetId) body = <PresetGrid presets={presets} />
  else if (!entry)
    body = (
      <EmptyLine
        framed
        action={
          <AppLinkTo link={plainLink('/accounts/new')} className="link">
            {t('presets.pickAnother')}
          </AppLinkTo>
        }
      >
        {t('presets.unknown', { id: presetId })}
      </EmptyLine>
    )
  else body = <AccountForm key={presetId} entry={entry} newId={nextAccountId(ids)} takenIds={ids} changeLink={plainLink('/accounts/new')} />

  return (
    <div className="page acct-page acct-new">
      <DetailHeader crumbs={crumbs} title={t('add')} />
      {body}
    </div>
  )
}

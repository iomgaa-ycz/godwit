import { useQueryClient } from '@tanstack/react-query'
import { useParams } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DetailHeader } from '../../components/blocks/DetailHeader'
import { DataState } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { AppLinkTo } from '../../components/ui/app-link'
import { useAccount } from '../../data'
import { failureCode } from '../../data/errors'
import { accountKey } from '../../data/views/writes'
import { accountLink, plainLink } from '../../lib/links'
import { useHasPermission } from '../../runtime'
import './accounts.css'
import { AccountForm } from './form'
import { NS } from './i18n'

/** `/accounts/$id/edit` 编辑账号: the add-account form, filled from the account file. */
export default function AccountEditPage() {
  const { t } = useTranslation(NS)
  const canManage = useHasPermission('accounts.manage')
  const canReadAccounts = useHasPermission('accounts.read_all')
  const allowed = canManage && canReadAccounts
  const { id } = useParams({ from: '/accounts/$id/edit' })
  const client = useQueryClient()
  const query = useAccount(id, { enabled: allowed })
  // A new generation fills the form again from the file as it is now.
  const [generation, setGeneration] = useState(0)
  const missing = query.isError && failureCode(query.error) === 'account_not_found'
  const view = missing ? undefined : query.data
  const reload = async (): Promise<boolean> => {
    // A refetch that was held back (a ban, a session fault) hands back the cached answer: only a read that really came in counts.
    const before = client.getQueryState(accountKey(id))?.dataUpdatedAt
    const read = await query.refetch()
    if (!read.isSuccess || read.dataUpdatedAt === before) return false
    setGeneration((g) => g + 1)
    return true
  }
  const body = !allowed ? (
    <EmptyLine framed>{t('noPermissionManage')}</EmptyLine>
  ) : view ? (
    <AccountForm key={`${id}:${generation}`} detail={view} onReload={reload} />
  ) : query.isPending || (query.isError && !missing) ? (
    <DataState query={query} framed />
  ) : (
    <EmptyLine
      framed
      action={
        <AppLinkTo link={plainLink('/accounts')} className="link">
          {t('detail.notFoundBack')}
        </AppLinkTo>
      }
    >
      {t('detail.notFound', { id })}
    </EmptyLine>
  )
  return (
    <div className="page acct-page acct-edit">
      <DetailHeader
        crumbs={[{ label: t('nav.accounts'), link: plainLink('/accounts') }, { label: id, mono: true, link: accountLink(id) }, { label: t('edit') }]}
        title={t('editTitle', { id })}
      />
      {body}
    </div>
  )
}

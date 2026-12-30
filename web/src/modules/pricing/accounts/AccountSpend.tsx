import { useTranslation } from 'react-i18next'
import { Na } from '../../../components/ui/page'
import type { AccountsColumnContext } from '../../../runtime'
import { TableNote } from '../calls/TableNote'
import { totalSpend } from '../shared/amount'
import { Spend, SpendGaps } from '../shared/Spend'
import { NS_PRICING_ACCOUNTS } from './i18n'

export function AccountSpendHead() {
  const { t } = useTranslation(NS_PRICING_ACCOUNTS)
  return <>{t('spendDay')}</>
}

export function AccountSpend({ account, day, failed }: AccountsColumnContext & { account: string }) {
  const { t } = useTranslation()
  if (day === undefined) return failed ? <span>{t('data.failed')}</span> : <span className="late">{t('data.loading')}</span>
  const group = day.groups?.find((g) => g.key === account)
  if (group === undefined) return <Na />
  return (
    <>
      <Spend amount={totalSpend(group)} rates={day} />
      <span className="flex flex-col items-end text-[12px] leading-4 whitespace-normal">
        <SpendGaps audience="admin" counts={group} search={{ account, period: '24h' }} />
      </span>
    </>
  )
}

export function AccountSpendFoot({ day }: Pick<AccountsColumnContext, 'day'>) {
  return day === undefined ? null : <TableNote rates={day} />
}

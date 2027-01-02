import { useTranslation } from 'react-i18next'
import { Na } from '../../../components/ui/page'
import type { AccountsColumnContext } from '../../../runtime'
import { TotalPeek } from '../calls/TotalPeek'
import { totalSpend } from '../shared/amount'
import { Spend } from '../shared/Spend'
import { NS_PRICING_ACCOUNTS } from './i18n'

export function AccountSpendHead() {
  const { t } = useTranslation(NS_PRICING_ACCOUNTS)
  return <>{t('spendDay')}</>
}

export function AccountSpend({ account, day, failed }: AccountsColumnContext & { account: string }) {
  const { t } = useTranslation(NS_PRICING_ACCOUNTS)
  if (day === undefined) return failed ? <span>{t('data.failed')}</span> : <span className="late">{t('data.loading')}</span>
  const group = day.groups?.find((g) => g.key === account)
  if (group === undefined) return <Na />
  return (
    <TotalPeek title={t('spendDay')} total={group} rates={day} search={{ account, period: '24h' }} account={account}>
      <Spend amount={totalSpend(group)} rates={day} />
    </TotalPeek>
  )
}

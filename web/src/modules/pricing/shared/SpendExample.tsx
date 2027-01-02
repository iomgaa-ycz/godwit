import type { Context } from '@deepseek-ai/cordis'
import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import { registerSlot, type KitSlotProps } from '../../../runtime'
import { totalListSpend, totalSpend } from './amount'
import { NS_PRICING } from './i18n'
import { Spend } from './Spend'
import { SpendPeek } from './SpendPeek'

function SpendExample({ stats }: KitSlotProps) {
  const { t } = useTranslation(NS_PRICING)
  const plan = useMayIncludePlans()
  const spent = totalSpend(stats.total)
  const rows = [
    { name: t('total'), value: <Spend amount={spent} rates={stats} /> },
    { name: t('listSpend'), value: <Spend amount={totalListSpend(stats.total)} rates={stats} /> },
  ]
  return (
    <SpendPeek title={t('spend')} rates={stats} audience="admin" plan={plan} rows={rows} gaps={{ counts: stats.total }}>
      <Spend amount={spent} rates={stats} precision="headline" />
    </SpendPeek>
  )
}

export function registerSpendExample(ctx: Context): void {
  registerSlot(ctx, 'kit:figures', { id: 'spend', order: 10, render: (props) => <SpendExample {...props} /> })
}

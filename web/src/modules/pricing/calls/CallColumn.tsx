import { useTranslation } from 'react-i18next'
import { useMayIncludePlans } from '../../../components/money/plans'
import type { RateFields } from '../../../data'
import { NS_PRICING } from '../shared/i18n'
import { SpendPeek } from '../shared/SpendPeek'

export function CallSpendHead({ rates }: { rates: RateFields }) {
  const { t } = useTranslation(NS_PRICING)
  const plan = useMayIncludePlans()
  return (
    <SpendPeek title={t('spend')} rates={rates} audience="admin" plan={plan}>
      {t('spend')}
    </SpendPeek>
  )
}

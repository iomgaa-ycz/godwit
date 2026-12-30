import { useTranslation } from 'react-i18next'
import { NS_PRICING } from '../shared/i18n'

export function CallSpendHead() {
  const { t } = useTranslation(NS_PRICING)
  return <>{t('spend')}</>
}

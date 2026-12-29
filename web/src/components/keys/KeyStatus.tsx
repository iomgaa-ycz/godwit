import { useTranslation } from 'react-i18next'
import { Badge } from '../ui/badge'
import { NS_KEYS } from './i18n'
import type { KeyItem } from './scope'

export function KeyStatus({ status }: { status: KeyItem['status'] }) {
  const { t } = useTranslation(NS_KEYS)
  return <Badge tone={status === 'expired' ? 'amber' : 'gray'}>{t(`status.${status}`)}</Badge>
}

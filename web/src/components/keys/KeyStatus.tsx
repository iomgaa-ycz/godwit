import { useTranslation } from 'react-i18next'
import { Badge } from '../ui/badge'
import { NS_KEYS } from './i18n'
import type { KeyItem } from './scope'

/** The status of a key. One that works steps back; one that ran out asks to be looked at, one that was disabled is history. */
export function KeyStatus({ status }: { status: KeyItem['status'] }) {
  const { t } = useTranslation(NS_KEYS)
  return <Badge tone={status === 'expired' ? 'amber' : 'gray'}>{t(`status.${status}`)}</Badge>
}

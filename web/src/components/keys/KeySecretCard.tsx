import { TriangleAlert } from 'lucide-react'
import { useEffect, useRef, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../ui/button'
import { CopyButton } from '../ui/copy-button'
import { NS_KEYS } from './i18n'

/**
 * The plaintext of a key just made or rotated: the only place it is ever
 * written. It takes focus so that it is not missed. The card keeps nothing:
 * `onDismiss` is where the caller drops the secret it holds, the `reset()` of
 * its write included. A caller that shows another key in its place drops it
 * the same way.
 */
export function KeySecretCard({
  name,
  secret,
  rotated = false,
  onDismiss,
  cardRef,
}: {
  name: string
  secret: string
  rotated?: boolean
  onDismiss: () => void
  /** Optional ref so a closing confirmation dialog can hand focus directly to the card. */
  cardRef?: RefObject<HTMLDivElement | null>
}) {
  const { t } = useTranslation(NS_KEYS)
  const local = useRef<HTMLDivElement | null>(null)
  const card = cardRef ?? local
  useEffect(() => card.current?.focus(), [card])
  const title = t(rotated ? 'secret.rotated' : 'secret.created', { name })
  return (
    <div ref={card} className="keycard" role="group" aria-label={title} tabIndex={-1}>
      <p className="keycard__title">{title}</p>
      <code className="keycard__secret mono">{secret}</code>
      <p className="keycard__warn">
        <TriangleAlert size={14} strokeWidth={2} aria-hidden="true" />
        {t('secret.once')}
      </p>
      <div className="keycard__acts">
        <CopyButton text={secret} label={t('secret.copy')} showLabel variant="primary" size="sm" />
        <Button variant="secondary" size="sm" onClick={onDismiss}>
          {t('secret.done')}
        </Button>
      </div>
    </div>
  )
}

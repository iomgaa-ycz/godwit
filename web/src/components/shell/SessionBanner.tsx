import { useTranslation } from 'react-i18next'
import { retrySession } from '../../app/session'
import { retryHold, useHold, useSession } from '../../data'
import { Button } from '../ui/button'
import { Note } from '../ui/note'

export function SessionBanner() {
  const { t } = useTranslation()
  const session = useSession()
  const hold = useHold()
  if (!session.fault && !session.signOutFailed && !hold) return null
  return (
    <div className="page page--banner">
      {session.fault ? (
        <Note
          tone="error"
          action={
            <Button variant="secondary" size="sm" onClick={() => void retrySession()}>
              {t('session.retry')}
            </Button>
          }
        >
          {t(`session.fault.${session.fault}`)}
        </Note>
      ) : null}
      {hold && !session.fault ? (
        <Note
          tone="error"
          action={
            <Button variant="secondary" size="sm" onClick={() => void retryHold()}>
              {t('session.retry')}
            </Button>
          }
        >
          {t(`session.fault.${hold.code}`)}
        </Note>
      ) : null}
      {session.signOutFailed ? <Note tone="error">{t('session.signOutFailed')}</Note> : null}
    </div>
  )
}

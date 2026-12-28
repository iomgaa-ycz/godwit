import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { retrySession } from '../../app/session'
import { Button } from '../../components/ui/button'
import { Note } from '../../components/ui/note'
import { useSession } from '../../data'

/** The one primary button of these pages, over the whole width. */
export function SubmitButton({ ready, pending, children }: { ready: boolean; pending: boolean; children: string }) {
  return (
    <Button type="submit" variant="primary" size="lg" className="signin__submit" disabled={!ready || pending} aria-busy={pending}>
      {pending ? <Loader2 size={14} strokeWidth={2} className="spin" aria-hidden="true" /> : null}
      {children}
    </Button>
  )
}

/** On a page opened before the gateway could be asked whether it belongs here: what is wrong, and a retry. */
export function GateFault() {
  const { t } = useTranslation()
  const { fault } = useSession()
  if (!fault) return null
  return (
    <Note
      tone="error"
      action={
        <Button variant="secondary" size="xs" onClick={() => void retrySession()}>
          {t('session.retry')}
        </Button>
      }
    >
      {t(`session.fault.${fault}`)}
    </Note>
  )
}

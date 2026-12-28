import { useTranslation } from 'react-i18next'
import { PasswordFields, usePasswordChange } from '../../components/account/PasswordFields'
import { Button } from '../../components/ui/button'
import { Note } from '../../components/ui/note'
import { signOut, useSession } from '../../data'
import { AuthCanvas } from './AuthCanvas'
import { GateFault, SubmitButton } from './parts'

/** The gate of a temporary password: nothing of the console is there until a new one is set, or the user leaves. */
export default function ChangePasswordPage() {
  const { t } = useTranslation()
  const { signingOut, signOutFailed } = useSession()
  const form = usePasswordChange()
  return (
    <AuthCanvas title={t('password.forcedTitle')} sub={t('password.forcedSub')} onSubmit={form.submit}>
      <GateFault />
      {signOutFailed ? <Note tone="error">{t('session.signOutFailed')}</Note> : null}
      <PasswordFields form={form} currentLabel={t('password.temporary')} size="lg" autoFocus />
      <SubmitButton ready={form.ready} pending={form.state.pending}>
        {t('password.submit')}
      </SubmitButton>
      <Button variant="secondary" size="lg" className="signin__submit" disabled={signingOut} onClick={() => void signOut()}>
        {t('header.signOut')}
      </Button>
    </AuthCanvas>
  )
}

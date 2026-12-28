import { useNavigate, useRouter, useSearch } from '@tanstack/react-router'
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { safeNext } from '../../app/session'
import { problemOf } from '../../components/account/problem'
import { Field, Input, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { PasswordInput } from '../../components/ui/password-input'
import { signIn, useAction, useSession, type Notice } from '../../data'
import { AuthCanvas } from './AuthCanvas'
import { SubmitButton } from './parts'

const NOTICE: Record<Notice, string> = { initialized: 'signIn.initialized', already_initialized: 'signIn.alreadyInitialized', password_changed: 'signIn.passwordChanged' }

export default function SignInPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const router = useRouter()
  const { next } = useSearch({ from: '/sign-in' })
  const { expired, notice } = useSession()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [run, state] = useAction(signIn)
  const id = useFieldId('signin')
  const name = username.trim()
  const ready = name !== '' && password !== ''
  const problem = problemOf(t, state, { unauthorized: 'signIn.invalid', bad_request: 'signIn.badFormat', login_not_effective: 'signIn.notEffective', network_error: 'signIn.incomplete' }, 'signIn.incomplete')
  const told = notice ? NOTICE[notice] : expired ? 'signIn.expired' : null

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!ready || state.pending) return
    const answer = await run({ username: name, password })
    if (answer === 'change_password') void navigate({ to: '/change-password', replace: true })
    else if (answer === 'ok') void navigate({ ...safeNext(next, router), replace: true } as unknown as Parameters<typeof navigate>[0])
  }

  return (
    <AuthCanvas title={t('signIn.title')} sub={t('signIn.console')} onSubmit={submit}>
      {told ? <Note>{t(told)}</Note> : null}
      <Field label={t('signIn.username')} htmlFor={`${id}-username`}>
        <Input
          id={`${id}-username`}
          name="username"
          size="lg"
          autoFocus
          autoComplete="username"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          value={username}
          invalid={state.error === 'unauthorized' || state.error === 'bad_request'}
          onChange={(e) => setUsername(e.target.value)}
        />
      </Field>
      <Field label={t('signIn.password')} htmlFor={`${id}-password`} error={problem ?? undefined}>
        <PasswordInput id={`${id}-password`} name={t('signIn.password')} size="lg" autoComplete="current-password" value={password} invalid={problem !== null} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <SubmitButton ready={ready} pending={state.pending}>
        {t('signIn.submit')}
      </SubmitButton>
      <p className="signin__foot">{t('signIn.foot')}</p>
    </AuthCanvas>
  )
}

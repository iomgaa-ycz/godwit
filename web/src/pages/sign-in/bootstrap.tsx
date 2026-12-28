import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { passwordFits, problemOf } from '../../components/account/problem'
import { Field, Input, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { PasswordInput } from '../../components/ui/password-input'
import { bootstrap, useAction } from '../../data'
import { AuthCanvas } from './AuthCanvas'
import { GateFault, SubmitButton } from './parts'

/** The gateway's own rule for a username, and the names it keeps for itself. */
const USERNAME = /^[a-z][a-z0-9_-]{2,31}$/
const RESERVED = new Set(['none', 'system', 'admin-bootstrap', 'me', 'my', 'all'])

/** First set-up: the token from the gateway's own file, and the first administrator. The session leads to the sign-in page afterwards. */
export default function BootstrapPage() {
  const { t } = useTranslation()
  const [token, setToken] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const [tried, setTried] = useState(false)
  const [run, state] = useAction(bootstrap)
  const id = useFieldId('bootstrap')
  const code = token.trim()
  const name = username.trim()
  const nameProblem = RESERVED.has(name) ? 'bootstrap.usernameReserved' : USERNAME.test(name) ? null : 'bootstrap.usernameRule'
  const passwordProblem = passwordFits(password) ? null : 'password.length'
  const againProblem = again === password ? null : 'password.mismatch'
  const said = (key: string | null) => (tried && key ? t(key) : undefined)
  const wrongToken = state.error === 'unauthorized'
  const problem = wrongToken ? null : problemOf(t, state, { bad_request: 'bootstrap.refused' }, 'bootstrap.incomplete')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (state.pending) return
    setTried(true)
    if (nameProblem === null && passwordProblem === null && againProblem === null) void run({ bootstrap_token: code, username: name, password })
  }

  return (
    <AuthCanvas title={t('bootstrap.title')} sub={t('bootstrap.sub')} onSubmit={submit}>
      <GateFault />
      {problem ? <Note tone="error">{problem}</Note> : null}
      <Field label={t('bootstrap.token')} htmlFor={`${id}-token`} hint={t('bootstrap.tokenHint')} error={wrongToken ? t('bootstrap.invalid') : undefined}>
        <Input
          id={`${id}-token`}
          className="mono"
          size="lg"
          autoFocus
          autoComplete="off"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          value={token}
          invalid={wrongToken}
          onChange={(e) => setToken(e.target.value)}
        />
      </Field>
      <Field label={t('bootstrap.username')} htmlFor={`${id}-username`} hint={t('bootstrap.usernameRule')} error={said(nameProblem)}>
        <Input
          id={`${id}-username`}
          name="username"
          size="lg"
          autoComplete="username"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          value={username}
          invalid={said(nameProblem) !== undefined}
          onChange={(e) => setUsername(e.target.value)}
        />
      </Field>
      <Field label={t('bootstrap.password')} htmlFor={`${id}-password`} hint={t('bootstrap.passwordRule')} error={said(passwordProblem)}>
        <PasswordInput id={`${id}-password`} name={t('bootstrap.password')} size="lg" autoComplete="new-password" value={password} invalid={said(passwordProblem) !== undefined} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <Field label={t('bootstrap.again')} htmlFor={`${id}-again`} error={said(againProblem)}>
        <PasswordInput id={`${id}-again`} name={t('bootstrap.again')} size="lg" autoComplete="new-password" value={again} invalid={said(againProblem) !== undefined} onChange={(e) => setAgain(e.target.value)} />
      </Field>
      <SubmitButton ready={code !== '' && name !== '' && password !== '' && again !== ''} pending={state.pending}>
        {t('bootstrap.submit')}
      </SubmitButton>
    </AuthCanvas>
  )
}

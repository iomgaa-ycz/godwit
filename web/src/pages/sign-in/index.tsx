import { useNavigate, useRouter, useSearch } from '@tanstack/react-router'
import { Eye, EyeOff, Loader2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { safeNext } from '../../app/session'
import { Wordmark } from '../../components/shell/Wordmark'
import { Button } from '../../components/ui/button'
import { Field, Input, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { signIn, useAction, useSession } from '../../data'
import './sign-in.css'

/** Reason code of a failed sign-in → the sentence under the field. Codes never reach the page. */
const MESSAGE: Record<string, string> = {
  unauthorized: 'signIn.invalid',
  banned: 'signIn.banned',
  insecure_transport: 'signIn.insecureTransport',
  cross_origin: 'signIn.crossOrigin',
  remote_disabled: 'signIn.remoteDisabled',
  login_not_effective: 'signIn.notEffective',
}

/**
 * `/sign-in`: the admin key, nothing else. Drawn without the shell. The key
 * lives in this form's state and in the request body, shown only while the
 * reader asks to see it; once the gateway has confirmed the session it goes to
 * `next` or the home page.
 */
export default function SignInPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const router = useRouter()
  const { next } = useSearch({ from: '/sign-in' })
  const { expired } = useSession()
  const [key, setKey] = useState('')
  const [shown, setShown] = useState(false)
  const [run, state] = useAction(signIn)
  const id = useFieldId('key')
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (key === '' || state.pending) return
    if ((await run(key)) === 'ok') void navigate({ ...safeNext(next, router), replace: true } as unknown as Parameters<typeof navigate>[0])
  }
  return (
    <form className="signin" onSubmit={submit}>
      <h1 className="sr-only">{t('signIn.title')}</h1>
      <div className="signin__brand" aria-hidden="true">
        <span className="wordmark">
          <Wordmark />
        </span>
        <span className="signin__sub">{t('signIn.console')}</span>
      </div>
      {expired ? <Note>{t('signIn.expired')}</Note> : null}
      <Field label={t('signIn.key')} htmlFor={id} error={state.error ? t(MESSAGE[state.error] ?? 'signIn.incomplete') : undefined}>
        <Input
          id={id}
          type={shown ? 'text' : 'password'}
          size="md"
          autoFocus
          autoComplete="current-password"
          autoCapitalize="none"
          spellCheck={false}
          value={key}
          invalid={!!state.error}
          onChange={(e) => setKey(e.target.value)}
          suffix={
            <Button variant="ghost" size="xs" icon aria-label={t(shown ? 'signIn.hide' : 'signIn.show')} onClick={() => setShown(!shown)}>
              {shown ? <EyeOff size={16} strokeWidth={2} aria-hidden="true" /> : <Eye size={16} strokeWidth={2} aria-hidden="true" />}
            </Button>
          }
        />
      </Field>
      <Button type="submit" variant="primary" size="md" disabled={key === '' || state.pending} aria-busy={state.pending}>
        {state.pending ? <Loader2 size={14} strokeWidth={2} className="spin" aria-hidden="true" /> : null}
        {t('signIn.submit')}
      </Button>
    </form>
  )
}

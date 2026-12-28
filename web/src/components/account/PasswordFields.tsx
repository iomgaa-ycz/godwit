import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { changeMyPassword, useAction, useSession } from '../../data'
import { Field, useFieldId } from '../ui/field'
import { Note } from '../ui/note'
import { PasswordInput } from '../ui/password-input'
import { passwordFits, problemOf } from './problem'

/**
 * The state of a password change, shared by the page that forces one and the
 * dialog that offers one. A new password ends the session, so there is no
 * "done" here: the session leads to the sign-in page. A wrong current password
 * stays in the form, beside the field it is about.
 */
export function usePasswordChange() {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [tried, setTried] = useState(false)
  const [run, state, reset] = useAction(changeMyPassword)
  const nextProblem = !passwordFits(next) ? 'password.length' : next === current ? 'password.same' : null
  const againProblem = again === next ? null : 'password.mismatch'
  const ready = current !== '' && next !== '' && again !== '' && !state.pending
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready) return
    setTried(true)
    if (nextProblem === null && againProblem === null) void run({ current_password: current, new_password: next })
  }
  /** An edit answers what was said about the form: the gateway's last word goes. */
  const edit = (set: (v: string) => void) => (v: string) => {
    if (state.error !== null) reset()
    set(v)
  }
  return {
    current: { value: current, set: edit(setCurrent) },
    next: { value: next, set: edit(setNext), problem: tried ? nextProblem : null },
    again: { value: again, set: edit(setAgain), problem: tried ? againProblem : null },
    state,
    ready,
    submit,
  }
}

export function PasswordFields({ form, currentLabel, size, autoFocus }: { form: ReturnType<typeof usePasswordChange>; currentLabel: string; size: 'md' | 'lg'; autoFocus?: boolean }) {
  const { t } = useTranslation()
  const { capabilities } = useSession()
  const id = useFieldId('password')
  const wrong = form.state.error === 'invalid_current_password'
  const problem = wrong ? null : problemOf(t, form.state, { bad_request: 'password.refused', network_error: 'password.unknown', bad_answer: 'password.unknown' }, 'password.incomplete')
  const rows = [
    { key: 'current', label: currentLabel, field: form.current, error: wrong ? t('password.wrong') : undefined, hint: undefined, fill: 'current-password' },
    { key: 'next', label: t('password.next'), field: form.next, error: form.next.problem ? t(form.next.problem) : undefined, hint: t('password.rule'), fill: 'new-password' },
    { key: 'again', label: t('password.again'), field: form.again, error: form.again.problem ? t(form.again.problem) : undefined, hint: undefined, fill: 'new-password' },
  ]
  return (
    <>
      {/* For the browser's password store, which files the new password under this name. */}
      <input type="text" name="username" autoComplete="username" value={capabilities?.actor?.username ?? ''} readOnly hidden />
      {problem ? <Note tone="error">{problem}</Note> : null}
      {rows.map((r) => (
        <Field key={r.key} label={r.label} htmlFor={`${id}-${r.key}`} error={r.error} hint={r.hint}>
          <PasswordInput id={`${id}-${r.key}`} name={r.label} size={size} autoFocus={autoFocus && r.key === 'current'} autoComplete={r.fill} value={r.field.value} invalid={r.error !== undefined} onChange={(e) => r.field.set(e.target.value)} />
        </Field>
      ))}
    </>
  )
}

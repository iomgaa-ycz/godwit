import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { passwordFits } from '../../components/account/problem'
import { Button } from '../../components/ui/button'
import { AlertDialog, Dialog } from '../../components/ui/dialog'
import { Field, Input, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { PasswordInput } from '../../components/ui/password-input'
import { Segmented } from '../../components/ui/segmented'
import { changeUserRole, createUser, disableUser, enableUser, resetUserPassword, useTeamWrite, type TeamUser } from '../../data'
import type { UserAct } from './bits'
import { NS } from './i18n'
import { teamProblem } from './problem'

type Role = TeamUser['role']

const USERNAME = /^[a-z][a-z0-9_-]{2,31}$/

interface Props {
  user: TeamUser
  onClose: () => void
  /** The user as the write left it; null when it tells none. */
  onDone: (user: TeamUser | null) => void
  returnFocus: () => HTMLElement | null
}

/** One thing done to one user, or a new user. All but disabling need the browser session, and say so. */
export function UserDialog({ act, user, taken, ...rest }: Omit<Props, 'user'> & { act: UserAct | 'create'; user: TeamUser | null; taken: readonly string[] }) {
  if (user === null) return <CreateUser taken={taken} {...rest} />
  if (act === 'disable') return <DisableUser user={user} {...rest} />
  if (act === 'role') return <ChangeRole user={user} {...rest} />
  return <NewPassword act={act === 'enable' ? 'enable' : 'password'} user={user} {...rest} />
}

function Shell({ title, text, form, submit, ready, pending, problem, onSubmit, onClose, returnFocus, children }: { title: string; text?: string; form: string; submit: string; ready: boolean; pending: boolean; problem: string | null; onSubmit: () => void; onClose: () => void; returnFocus: Props['returnFocus']; children?: ReactNode }) {
  const { t } = useTranslation(NS)
  return (
    <Dialog
      open
      width={440}
      onOpenChange={(o) => {
        if (!o && !pending) onClose()
      }}
      returnFocus={returnFocus}
      title={title}
      description={text}
      actions={
        <>
          <Button variant="secondary" size="sm" disabled={pending} onClick={onClose}>
            {t('cancel')}
          </Button>
          <Button type="submit" form={form} variant="primary" size="sm" disabled={!ready || pending} aria-busy={pending}>
            {submit}
          </Button>
        </>
      }
    >
      <form
        id={form}
        className="acct-form team-form"
        onSubmit={(e: FormEvent) => {
          e.preventDefault()
          if (ready && !pending) onSubmit()
        }}
      >
        <BrowserOnly>{t('browserOnly')}</BrowserOnly>
        {problem ? <Note tone="error">{problem}</Note> : null}
        {children}
      </form>
    </Dialog>
  )
}

/** A temporary password typed twice. It lives in the dialog and goes with it. */
function useTemporary(onEdit: () => void) {
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const edit = (set: (v: string) => void) => (v: string) => {
    onEdit()
    set(v)
  }
  return { next, again, setNext: edit(setNext), setAgain: edit(setAgain), ready: passwordFits(next) && again === next }
}

function Temporary({ form, hint, autoFocus }: { form: ReturnType<typeof useTemporary>; hint: string; autoFocus?: boolean }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('temporary')
  // What is not finished yet is not wrong yet.
  const [left, setLeft] = useState({ next: false, again: false })
  const short = left.next && form.next !== '' && !passwordFits(form.next)
  const other = left.again && form.again !== '' && form.again !== form.next
  return (
    <>
      <Field label={t('dialog.temporary')} htmlFor={`${id}-next`} hint={hint} error={short ? t('dialog.length') : undefined}>
        <PasswordInput id={`${id}-next`} name={t('dialog.temporary')} size="md" autoFocus={autoFocus} autoComplete="new-password" value={form.next} invalid={short} onBlur={() => setLeft((l) => ({ ...l, next: true }))} onChange={(e) => form.setNext(e.target.value)} />
      </Field>
      <Field label={t('dialog.again')} htmlFor={`${id}-again`} error={other ? t('dialog.mismatch') : undefined}>
        <PasswordInput id={`${id}-again`} name={t('dialog.again')} size="md" autoComplete="new-password" value={form.again} invalid={other} onBlur={() => setLeft((l) => ({ ...l, again: true }))} onChange={(e) => form.setAgain(e.target.value)} />
      </Field>
    </>
  )
}

function CreateUser({ taken, onDone, onClose, returnFocus }: Omit<Props, 'user'> & { taken: readonly string[] }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('user')
  const [username, setUsername] = useState('')
  const [role, setRole] = useState<Role>('member')
  const [run, state, reset] = useTeamWrite('team_user', createUser)
  const clear = () => {
    if (state.error !== null) reset()
  }
  const password = useTemporary(clear)
  const name = username.trim()
  const wrong = name === '' ? null : !USERNAME.test(name) ? 'dialog.usernameRule' : taken.includes(name) ? 'dialog.usernameTaken' : null
  return (
    <Shell
      title={t('dialog.create')}
      form={`${id}-form`}
      submit={t('dialog.createDo')}
      ready={name !== '' && wrong === null && password.ready}
      pending={state.pending}
      problem={teamProblem(t, state)}
      onClose={onClose}
      returnFocus={returnFocus}
      onSubmit={() => void run({ username: name, role, password: password.next }).then((u) => u && onDone(u))}
    >
      <Field label={t('dialog.username')} htmlFor={`${id}-name`} hint={t('dialog.usernameRule')} error={wrong ? t(wrong) : undefined}>
        <Input
          id={`${id}-name`}
          size="md"
          autoFocus
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={username}
          invalid={wrong !== null}
          onChange={(e) => {
            clear()
            setUsername(e.target.value)
          }}
        />
      </Field>
      <div className="field">
        <span className="field__label" aria-hidden="true">
          {t('role.label')}
        </span>
        <Segmented<Role> label={t('role.label')} value={role} onChange={setRole} options={(['member', 'admin'] as const).map((value) => ({ value, label: t(`role.${value}`) }))} />
      </div>
      <Temporary form={password} hint={t('dialog.lengthHint')} />
    </Shell>
  )
}

function ChangeRole({ user, onDone, onClose, returnFocus }: Props) {
  const { t } = useTranslation(NS)
  const id = useFieldId('role')
  const [run, state] = useTeamWrite('team_user', changeUserRole)
  const next: Role = user.role === 'admin' ? 'member' : 'admin'
  const role = t(`role.${next}`)
  const clears = [...(user.extra_sources ? [t('user.sources')] : []), ...(user.extra_models ? [t('user.models')] : [])]
  return (
    <Shell
      title={t('dialog.roleTitle', { name: user.username, role })}
      text={t(next === 'admin' ? 'dialog.toAdmin' : 'dialog.toMember')}
      form={`${id}-form`}
      submit={t('dialog.roleDo', { role })}
      ready
      pending={state.pending}
      problem={teamProblem(t, state)}
      onClose={onClose}
      returnFocus={returnFocus}
      onSubmit={() => void run({ id: user.id, role: next }).then((u) => u && onDone(u))}
    >
      {next === 'admin' ? (
        <Note tone="warning">
          {t('dialog.toAdminClears')}
          {clears.length > 0 ? <strong className="team-clears">{t('dialog.clears', { list: clears.join(' · ') })}</strong> : null}
        </Note>
      ) : null}
    </Shell>
  )
}

function NewPassword({ act, user, onDone, onClose, returnFocus }: Props & { act: 'password' | 'enable' }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('password')
  const [run, state, reset] = useTeamWrite('team_user', act === 'enable' ? enableUser : resetUserPassword)
  const password = useTemporary(() => {
    if (state.error !== null) reset()
  })
  return (
    <Shell
      title={t(`dialog.${act}Title`, { name: user.username })}
      text={t(`dialog.${act}Text`)}
      form={`${id}-form`}
      submit={t(`dialog.${act}Do`)}
      ready={password.ready}
      pending={state.pending}
      problem={teamProblem(t, state, act === 'enable' ? 'failed.refusedOldPassword' : 'failed.refusedPassword')}
      onClose={onClose}
      returnFocus={returnFocus}
      onSubmit={() => void run({ id: user.id, password: password.next }).then((u) => u && onDone(u))}
    >
      <input type="text" name="username" autoComplete="username" value={user.username} readOnly hidden />
      <Temporary form={password} hint={t(act === 'enable' ? 'dialog.lengthHintNew' : 'dialog.lengthHint')} autoFocus />
    </Shell>
  )
}

function DisableUser({ user, onDone, onClose, returnFocus }: Props) {
  const { t } = useTranslation(NS)
  const [run, state] = useTeamWrite('team_user', disableUser)
  const problem = teamProblem(t, state)
  return (
    <AlertDialog
      open
      onOpenChange={(o) => {
        if (!o && !state.pending) onClose()
      }}
      returnFocus={returnFocus}
      title={t('dialog.disableTitle', { name: user.username })}
      description={t('dialog.disableText')}
      cancelLabel={t('cancel')}
      confirmLabel={t('dialog.disableDo')}
      pending={state.pending}
      onConfirm={() => void run(user.id).then((done) => done && onDone({ ...user, status: 'disabled' }))}
    >
      {problem ? <Note tone="error">{problem}</Note> : null}
    </AlertDialog>
  )
}

import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../components/ui/button'
import { Dialog } from '../../components/ui/dialog'
import { Field, Input, Textarea, useFieldId } from '../../components/ui/field'
import { Note } from '../../components/ui/note'
import { createGroup, updateGroup, useTeamWrite, type TeamGroup } from '../../data'
import { NS } from './i18n'
import { teamProblem } from './problem'

const NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/
const LONGEST = 512

/** The name and description of a new group, or of `group`. What it grants is ticked on the page. */
export function GroupDialog({ group, taken, onClose, onSaved, returnFocus }: { group: TeamGroup | null; taken: readonly string[]; onClose: () => void; onSaved: (g: TeamGroup) => void; returnFocus?: () => HTMLElement | null }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('group')
  const [name, setName] = useState(group?.name ?? '')
  const [description, setDescription] = useState(group?.description ?? '')
  const [create, created, forgetCreate] = useTeamWrite('team_group', createGroup)
  const [update, updated, forgetUpdate] = useTeamWrite('team_group', updateGroup)
  const state = group ? updated : created
  const typed = name.trim()
  const words = description.trim()
  const nameWrong = typed === '' ? null : !NAME.test(typed) ? 'groups.nameRule' : typed !== group?.name && taken.includes(typed) ? 'groups.nameTaken' : null
  const long = [...words].length > LONGEST
  const changed = group === null || typed !== group.name || words !== group.description
  const ready = typed !== '' && nameWrong === null && !long && changed && !state.pending
  const problem = teamProblem(t, state, 'failed.refusedName')
  const edit = (set: (v: string) => void) => (v: string) => {
    if (state.error !== null) (group ? forgetUpdate : forgetCreate)()
    set(v)
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!ready) return
    const saved = group
      ? await update({ name: group.name, ...(typed !== group.name ? { new_name: typed } : {}), ...(words !== group.description ? { description: words } : {}) })
      : await create({ name: typed, ...(words === '' ? {} : { description: words }) })
    if (saved !== null) onSaved(saved)
  }
  return (
    <Dialog
      open
      width={440}
      onOpenChange={(o) => {
        if (!o && !state.pending) onClose()
      }}
      title={t(group ? 'groups.editTitle' : 'groups.new')}
      returnFocus={returnFocus}
      actions={
        <>
          <Button variant="secondary" size="sm" disabled={state.pending} onClick={onClose}>
            {t('cancel')}
          </Button>
          <Button type="submit" form={`${id}-form`} variant="primary" size="sm" disabled={!ready} aria-busy={state.pending}>
            {t(group ? 'groups.save' : 'groups.create')}
          </Button>
        </>
      }
    >
      <form id={`${id}-form`} className="acct-form team-form" onSubmit={(e) => void submit(e)}>
        {problem ? <Note tone="error">{problem}</Note> : null}
        <Field label={t('groups.name')} htmlFor={`${id}-name`} hint={t('groups.nameRule')} error={nameWrong ? t(nameWrong) : undefined}>
          <Input id={`${id}-name`} size="md" autoFocus autoComplete="off" autoCapitalize="none" spellCheck={false} value={name} invalid={nameWrong !== null} onChange={(e) => edit(setName)(e.target.value)} />
        </Field>
        <Field label={t('groups.description')} htmlFor={`${id}-text`} error={long ? t('groups.descriptionLong') : undefined}>
          <Textarea id={`${id}-text`} rows={2} value={description} invalid={long} onChange={(e) => edit(setDescription)(e.target.value)} />
        </Field>
      </form>
    </Dialog>
  )
}

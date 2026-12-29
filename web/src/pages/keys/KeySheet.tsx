import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState } from '../../components/blocks/DataState'
import { choicesOf, KeyAccessForm, useGrants, type KeyFormTarget, type Pool } from '../../components/keys'
import { NS_KEYS } from '../../components/keys/i18n'
import { Field, Select, useFieldId } from '../../components/ui/field'
import { Sheet } from '../../components/ui/sheet'
import { changeKeyAccess, createKey, deriveKey, useTeamWrite, type ChangeKeyAccessBody, type CreateKeyBody, type DeriveKeyBody, type IssuedKey, type KeyAccessFields, type TeamKey, type TeamUser } from '../../data'
import { NS } from './i18n'

export type SheetTarget = { mode: 'create' } | { mode: 'derive'; base: TeamKey } | { mode: 'adjust'; base: TeamKey; parent: TeamKey | null }

/**
 * The panel the three forms share. What its owner may use is read before a
 * form is drawn. A press on the page behind leaves it open: what was typed is
 * only given up by Esc, the close button or Cancel.
 */
export function KeySheet({ target, owner = '', onClose, onIssued, returnFocus }: { target: SheetTarget; /** The owner a new key starts with. */ owner?: string; onClose: () => void; onIssued: (issued: IssuedKey) => void; returnFocus: () => HTMLElement | null }) {
  const { t } = useTranslation(NS_KEYS)
  const { users, pool, waiting } = useGrants()
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      className="sheet sheet--floating"
      title={t(`form.title.${target.mode}`)}
      description={target.mode === 'create' ? undefined : target.base.name}
      keepOpenOn={() => true}
      returnFocus={returnFocus}
    >
      {pool === null || users === undefined ? (
        <DataState query={waiting} />
      ) : target.mode === 'create' ? (
        <CreateForm users={users} pool={pool} initial={owner} onClose={onClose} onIssued={onIssued} />
      ) : (
        <BaseForm target={target} users={users} pool={pool} onClose={onClose} onIssued={onIssued} />
      )}
    </Sheet>
  )
}

type FormProps = { users: readonly TeamUser[]; pool: Pool; onClose: () => void; onIssued: (issued: IssuedKey) => void }

function CreateForm({ users, pool, initial, onClose, onIssued }: FormProps & { initial: string }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('owner')
  const active = useMemo(() => users.filter((u) => u.status === 'active'), [users])
  const [picked, setPicked] = useState(initial)
  // Someone disabled since is nobody's stand-in: the key waits until an owner is chosen again.
  const owner = active.find((u) => u.id === picked) ?? null
  const [run, state, reset] = useTeamWrite<[CreateKeyBody], IssuedKey>('team_key', createKey)
  const choices = useMemo(() => choicesOf(owner, pool), [owner, pool])
  const submit = async (access: KeyAccessFields, name: string) => {
    if (owner === null) return
    const issued = await run({ owner_id: owner.id, name, ...access })
    if (issued === null) return
    // The page holds the plaintext from here on; the write must not.
    reset()
    onIssued(issued)
  }
  return (
    <KeyAccessForm mode="create" scope="admin" scopeKey={owner?.id} choices={choices} state={state} complete={owner !== null} onSubmit={(access, name) => void submit(access, name)} onCancel={onClose}>
      <Field label={t('owner.label')} htmlFor={id} hint={t('owner.hint')}>
        <Select id={id} size="md" required value={owner?.id ?? ''} onChange={(e) => setPicked(e.target.value)}>
          {owner === null ? <option value="">{t('owner.pick')}</option> : null}
          {active.map((u) => (
            <option key={u.id} value={u.id}>
              {u.username}
            </option>
          ))}
        </Select>
      </Field>
    </KeyAccessForm>
  )
}

function BaseForm({ target, users, pool, onClose, onIssued }: FormProps & { target: Exclude<SheetTarget, { mode: 'create' }> }) {
  const { base } = target
  const [derive, derived, forget] = useTeamWrite<[DeriveKeyBody], IssuedKey>('team_key', deriveKey)
  const [change, changed] = useTeamWrite<[ChangeKeyAccessBody], TeamKey>('team_key', changeKeyAccess)
  const choices = useMemo(() => choicesOf(users.find((u) => u.id === base.owner_id) ?? null, pool), [users, base.owner_id, pool])
  const form: KeyFormTarget = target.mode === 'derive' ? { mode: 'derive', scope: 'admin', base } : { mode: 'adjust', scope: 'admin', base, parent: target.parent }
  const submit = async (access: KeyAccessFields, name: string) => {
    if (target.mode === 'adjust') {
      if ((await change({ id: base.id, ...access })) !== null) onClose()
      return
    }
    const issued = await derive({ parent_id: base.id, name, ...access })
    if (issued === null) return
    forget()
    onIssued(issued)
  }
  return <KeyAccessForm {...form} choices={choices} state={target.mode === 'derive' ? derived : changed} onSubmit={(access, name) => void submit(access, name)} onCancel={onClose} />
}

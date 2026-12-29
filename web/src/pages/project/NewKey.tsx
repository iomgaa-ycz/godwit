import { Plus } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { choicesOf, KeyAccessForm, KeySecretCard, mayUseProject, useGrants } from '../../components/keys'
import { Button } from '../../components/ui/button'
import { Field, Select, useFieldId } from '../../components/ui/field'
import { Sheet } from '../../components/ui/sheet'
import { createKey, useTeamWrite } from '../../data'
import { NS } from './i18n'

/** 新建 Key for this project, then its plaintext once: it lives in the write's state alone and is dropped when the card or the sheet closes. */
export function NewKey({ project }: { project: string }) {
  const { t } = useTranslation(NS)
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement | null>(null)
  return (
    <>
      <Button ref={button} variant={open ? 'secondary' : 'primary'} size="sm" onClick={() => setOpen(true)}>
        <Plus size={14} strokeWidth={2} aria-hidden="true" />
        {t('newKey.title')}
      </Button>
      {open ? <NewKeySheet project={project} onClose={() => setOpen(false)} returnFocus={() => button.current} /> : null}
    </>
  )
}

function NewKeySheet({ project, onClose, returnFocus }: { project: string; onClose: () => void; returnFocus: () => HTMLElement | null }) {
  const { t } = useTranslation(NS)
  const id = useFieldId('newkey')
  const { users, pool, waiting } = useGrants()
  const [picked, setPicked] = useState<string | null>(null)
  const [run, state, reset] = useTeamWrite('team_key', createKey)
  /** Who may hold a key of the project: the users who may use it. */
  const owners = useMemo(() => {
    const shown = pool?.projects.find((p) => p.name === project)
    return shown === undefined ? [] : (users ?? []).filter((u) => u.status === 'active' && mayUseProject(u, shown))
  }, [users, pool, project])
  // The only one there is need not be chosen. Whoever stands here is kept by ID: when they may no longer hold the key, nobody takes their place unasked.
  if (picked === null && owners.length === 1) setPicked(owners[0]?.id ?? null)
  const owner = owners.find((u) => u.id === picked) ?? null
  const choices = useMemo(() => (pool === null ? null : { ...choicesOf(owner, pool), projects: [project] }), [owner, pool, project])
  const close = () => {
    reset()
    onClose()
  }
  return (
    <Sheet
      open
      onOpenChange={(next) => {
        if (!next && !state.pending) close()
      }}
      keepOpenOn={() => true}
      returnFocus={returnFocus}
      className="sheet sheet--floating"
      title={t('newKey.title')}
      description={t('newKey.sub', { name: project })}
    >
      {state.result ? (
        <KeySecretCard name={state.result.item.name} secret={state.result.key} onDismiss={close} />
      ) : choices === null || users === undefined ? (
        <DataState query={waiting} />
      ) : owners.length === 0 ? (
        <EmptyLine>{t('newKey.noOwner')}</EmptyLine>
      ) : (
        <KeyAccessForm
          mode="create"
          scope="admin"
          scopeKey={owner?.id}
          project={project}
          choices={choices}
          state={state}
          complete={owner !== null}
          onCancel={close}
          onSubmit={(access, name) => {
            if (owner !== null) void run({ ...access, name, owner_id: owner.id })
          }}
        >
          <Field label={t('newKey.owner')} htmlFor={`${id}-owner`}>
            <Select id={`${id}-owner`} size="md" value={owner?.id ?? ''} onChange={(e) => setPicked(e.target.value)}>
              {owner === null ? <option value="">{t('newKey.pickOwner')}</option> : null}
              {owners.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.username}
                </option>
              ))}
            </Select>
          </Field>
        </KeyAccessForm>
      )}
    </Sheet>
  )
}

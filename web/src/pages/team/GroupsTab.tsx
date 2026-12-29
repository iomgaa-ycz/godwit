import { useSearch } from '@tanstack/react-router'
import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useMemo, useRef, useState, type Dispatch, type RefObject, type SetStateAction } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { useRewriteSearch } from '../../components/blocks/PageTabs'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { AlertDialog } from '../../components/ui/dialog'
import { Note } from '../../components/ui/note'
import { deleteGroup, updateGroup, useAccounts, useTeamGroups, useTeamUsers, useTeamWrite, type TeamGroup, type TeamUser } from '../../data'
import type { PoolAccount } from '../../data/views/rules'
import { teamLink } from '../../lib/links'
import { AccessCanvas } from './AccessCanvas'
import { groupDraft, groupPatch, isEmpty, type GroupEdits } from './access'
import { ExactAccess } from './ExactAccess'
import { GroupDialog } from './GroupDialog'
import { NS } from './i18n'
import { NarrowBars } from './NarrowBars'
import { teamProblem } from './problem'
import { SaveBar } from './SaveBar'
import { useSaved } from './saved'

const nameOf = (g: TeamGroup): string => g.name
const NO_USERS: readonly TeamUser[] = []

export type Drafts = Record<string, GroupEdits>

/** 分组与分源: the groups and what is left in effect on the left, what the chosen group grants on the right. */
export function GroupsTab({ drafts, setDrafts }: { drafts: Drafts; setDrafts: Dispatch<SetStateAction<Drafts>> }) {
  const { t } = useTranslation(NS)
  const search = useSearch({ from: '/team' })
  const rewrite = useRewriteSearch()
  const query = useTeamGroups()
  const accounts = useAccounts()
  const users = useTeamUsers()
  const [groups, put] = useSaved(query.data?.groups, query.dataUpdatedAt, nameOf)
  const [dialog, setDialog] = useState<'new' | 'edit' | null>(null)
  const [going, setGoing] = useState<TeamGroup | null>(null)
  const newGroupBtn = useRef<HTMLButtonElement>(null)
  const editGroupBtn = useRef<HTMLButtonElement>(null)

  if (groups === undefined) return <DataState query={query} framed />
  const selected = search.group === undefined ? groups[0] : groups.find((g) => g.name === search.group)
  const edit = (name: string, edits: GroupEdits | null) =>
    setDrafts((all) => {
      const { [name]: old, ...rest } = all
      return edits === null ? rest : { ...rest, [name]: { ...old, ...edits } }
    })
  const open = (name: string | undefined) => rewrite((prev) => ({ ...prev, group: name }))
  const dirty = (g: TeamGroup): boolean => drafts[g.name] !== undefined && !isEmpty(groupPatch(g, groupDraft(g, drafts[g.name])))

  return (
    <>
      <StaleNote query={query} />
      <div className="team-split">
        <div className="team-side">
          <section className="team-part" aria-label={t('groups.title')}>
            <header className="team-part__head">
              <h2 className="team-part__title">{t('groups.title')}</h2>
              <Button ref={newGroupBtn} variant="ghost" size="xs" onClick={() => setDialog('new')}>
                <Plus size={14} strokeWidth={2} aria-hidden="true" />
                {t('groups.new')}
              </Button>
            </header>
            {groups.length === 0 ? (
              <p className="team-quiet">{t('groups.none')}</p>
            ) : (
              <ul className="team-groups">
                {groups.map((g) => (
                  <li key={g.name} className={g === selected ? 'team-group is-on' : 'team-group'}>
                    <AppLinkTo link={teamLink('groups', { group: g.name })} resetScroll={false} className="team-group__link" aria-current={g === selected ? 'true' : undefined}>
                      <span className="team-group__name">{g.name}</span>
                      {dirty(g) ? <Badge tone="amber">{t('groups.unsaved')}</Badge> : null}
                      <span className="team-group__n">{t('groups.members', { count: g.members.length, n: g.members.length })}</span>
                    </AppLinkTo>
                    <Button variant="ghost" size="xs" icon className="team-group__del" aria-label={t('groups.delete', { name: g.name })} onClick={() => setGoing(g)}>
                      <Trash2 size={14} strokeWidth={2} aria-hidden="true" />
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </section>
          {selected ? <Side key={selected.name} group={selected} edits={drafts[selected.name]} groups={groups} users={users.data?.users ?? NO_USERS} pool={accounts.data?.accounts} poolQuery={accounts} /> : null}
        </div>
        <div className="team-main">
          {selected ? (
            <Grants
              key={selected.name}
              group={selected}
              edits={drafts[selected.name]}
              onEdit={(e) => edit(selected.name, e)}
              onSaved={(g) => {
                put(selected.name, g)
                edit(selected.name, null)
              }}
              onRename={() => setDialog('edit')}
              renameRef={editGroupBtn}
              users={users.data?.users}
              accounts={accounts}
            />
          ) : (
            <EmptyLine>{search.group === undefined ? t('groups.none') : t('groups.gone', { name: search.group })}</EmptyLine>
          )}
        </div>
      </div>
      {dialog !== null && (dialog === 'new' || selected) ? (
        <GroupDialog
          group={dialog === 'edit' ? (selected ?? null) : null}
          taken={groups.map((g) => g.name)}
          returnFocus={() => (dialog === 'edit' ? (editGroupBtn.current ?? newGroupBtn.current) : newGroupBtn.current)}
          onClose={() => setDialog(null)}
          onSaved={(g) => {
            const from = dialog === 'edit' ? selected?.name : undefined
            put(from ?? g.name, g)
            if (from !== undefined && from !== g.name && drafts[from] !== undefined) {
              edit(g.name, drafts[from])
              edit(from, null)
            }
            setDialog(null)
            open(g.name)
          }}
        />
      ) : null}
      {going ? (
        <DeleteGroup
          group={going}
          afterDelete={() => newGroupBtn.current}
          onClose={() => setGoing(null)}
          onDeleted={() => {
            put(going.name, null)
            edit(going.name, null)
            setGoing(null)
            if (selected?.name === going.name) open(undefined)
          }}
        />
      ) : null}
    </>
  )
}

function DeleteGroup({ group, afterDelete, onClose, onDeleted }: { group: TeamGroup; afterDelete: () => HTMLElement | null; onClose: () => void; onDeleted: () => void }) {
  const { t } = useTranslation(NS)
  const [run, state] = useTeamWrite('team_group', deleteGroup)
  const deleted = useRef(false)
  const n = group.members.length
  const problem = teamProblem(t, state)
  return (
    <AlertDialog
      open
      onOpenChange={(o) => {
        if (!o && !state.pending) onClose()
      }}
      title={t('groups.deleteTitle', { name: group.name })}
      description={n === 0 ? t('groups.deleteEmpty') : t('groups.deleteText', { count: n, n })}
      cancelLabel={t('cancel')}
      confirmLabel={t('groups.deleteConfirm')}
      pending={state.pending}
      returnFocus={() => (deleted.current ? afterDelete() : null)}
      onConfirm={() =>
        void run(group.name).then((done) => {
          if (!done) return
          deleted.current = true
          onDeleted()
        })
      }
    >
      {problem ? <Note tone="error">{problem}</Note> : null}
    </AlertDialog>
  )
}

/** Who is in the group as it is ticked now, and what the layers leave of its grants. */
function Side({ group, edits, groups, users, pool, poolQuery }: { group: TeamGroup; edits: GroupEdits | undefined; groups: readonly TeamGroup[]; users: readonly TeamUser[]; pool: readonly PoolAccount[] | undefined; poolQuery: ReturnType<typeof useAccounts> }) {
  const { t } = useTranslation(NS)
  const draft = useMemo(() => groupDraft(group, edits), [group, edits])
  const nameOfUser = (id: string): string => users.find((u) => u.id === id)?.username ?? group.members.find((m) => m.user_id === id)?.username ?? id
  return (
    <>
      <section className="team-part" aria-label={t('inGroup.title')}>
        <header className="team-part__head">
          <h2 className="team-part__title">
            {t('inGroup.title')} <span className="tnum">{draft.members.length}</span>
          </h2>
          <Button variant="ghost" size="xs" onClick={openMembers}>
            {t('inGroup.manage')}
          </Button>
        </header>
        {draft.members.length === 0 ? (
          <p className="team-quiet">{t('inGroup.none')}</p>
        ) : (
          <ul className="team-people">
            {draft.members.map((id) => (
              <li key={id}>
                <AppLinkTo link={teamLink('members', { user: id })} className="id-link">
                  {nameOfUser(id)}
                </AppLinkTo>
              </li>
            ))}
          </ul>
        )}
      </section>
      <section className="team-part" aria-label={t('bars.title')}>
        <header className="team-part__head">
          <h2 className="team-part__title">{t('bars.title')}</h2>
        </header>
        {pool === undefined ? <DataState query={poolQuery} /> : <NarrowBars group={group} draft={draft} groups={groups} users={users} pool={pool} />}
      </section>
    </>
  )
}

/** Opens the exact grants below the canvas and goes to the members in them. */
function openMembers(): void {
  const members = document.getElementById('team-members')
  const box = members?.closest('details')
  if (box) box.open = true
  members?.scrollIntoView?.({ block: 'center' })
  members?.querySelector('input')?.focus({ preventScroll: true })
}

function Grants({
  group,
  edits,
  onEdit,
  onSaved,
  onRename,
  renameRef,
  users,
  accounts,
}: {
  group: TeamGroup
  edits: GroupEdits | undefined
  onEdit: (e: GroupEdits | null) => void
  onSaved: (g: TeamGroup) => void
  onRename: () => void
  renameRef: RefObject<HTMLButtonElement | null>
  users: TeamUser[] | undefined
  accounts: ReturnType<typeof useAccounts>
}) {
  const { t } = useTranslation(NS)
  const head = useRef<HTMLHeadingElement>(null)
  const draft = useMemo(() => groupDraft(group, edits), [group, edits])
  const [run, state, reset] = useTeamWrite('team_group', updateGroup)
  const pool = accounts.data?.accounts
  const change = (e: GroupEdits) => {
    if (state.error !== null || state.result !== null) reset()
    onEdit(e)
  }
  const save = async () => {
    const saved = await run({ name: group.name, ...groupPatch(group, draft) })
    if (saved === null) return
    onSaved(saved)
    head.current?.focus({ preventScroll: true })
  }
  return (
    <>
      <header className="team-head">
        <div className="team-head__text">
          <h2 className="team-head__title" ref={head} tabIndex={-1}>
            {group.name}
          </h2>
          {group.description ? <p className="team-head__sub">{group.description}</p> : null}
        </div>
        <Button ref={renameRef} variant="secondary" size="sm" onClick={onRename}>
          <Pencil size={14} strokeWidth={2} aria-hidden="true" />
          {t('groups.edit')}
        </Button>
      </header>
      {pool === undefined ? (
        <DataState query={accounts} />
      ) : (
        <>
          <AccessCanvas pool={pool} draft={draft} onTags={(source_tags) => change({ sources: { ...draft.sources, source_tags } })} />
          <ExactAccess group={group} draft={draft} pool={pool} users={users} onChange={change} />
        </>
      )}
      <SaveBar group={group} draft={draft} state={state} onReset={() => (reset(), onEdit(null))} onSave={() => void save()} />
    </>
  )
}

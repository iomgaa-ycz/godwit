import { useSearch } from '@tanstack/react-router'
import { Ellipsis, Lock, Plus, Search } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { DataTable, rowLinkOf, type Column } from '../../components/blocks/DataTable'
import { FilterBar } from '../../components/blocks/FilterBar'
import { useRewriteSearch } from '../../components/blocks/PageTabs'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/field'
import { Joined } from '../../components/ui/joined'
import { Menu, MenuContent, MenuItem, MenuSeparator, MenuTrigger } from '../../components/ui/menu'
import { Na } from '../../components/ui/page'
import { useTeamUsers, type TeamUser } from '../../data'
import { teamLink } from '../../lib/links'
import { useNarrow } from '../../lib/narrow'
import { useCapabilityState } from '../../runtime'
import type { UserEdits } from './access'
import { actsOf, RoleBadge, UserStatus, type UserAct } from './bits'
import { NS } from './i18n'
import { useSaved } from './saved'
import { UserDialog } from './UserDialog'
import { UserSheet } from './UserSheet'

const idOf = (u: TeamUser): string => u.id
const SHOWN = 3

/** 成员管理: every user of the gateway; a row opens the user's own access beside the list. */
export function MembersTab() {
  const { t } = useTranslation(NS)
  const search = useSearch({ from: '/team' })
  const rewrite = useRewriteSearch()
  const narrow = useNarrow()
  const me = useCapabilityState()?.actor?.id
  const query = useTeamUsers()
  const [users, put] = useSaved(query.data?.users, query.dataUpdatedAt, idOf)
  const [q, setQ] = useState('')
  const [role, setRole] = useState<string | undefined>()
  const [status, setStatus] = useState<string | undefined>()
  const [drafts, setDrafts] = useState<Record<string, UserEdits>>({})
  const [asked, setAsked] = useState<{ act: UserAct; user: TeamUser } | 'create' | null>(null)
  const opener = useRef<HTMLElement | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  /** The row menu the open sheet was called from, which has the focus back; a sheet opened by its row gives it to the row. */
  const [menu, setMenu] = useState<{ user: string; button: HTMLElement } | null>(null)
  const [at, setAt] = useState(search.user)
  if (at !== search.user) {
    setAt(search.user)
    if (menu?.user !== search.user) setMenu(null)
  }

  if (users === undefined) return <DataState query={query} framed />
  const needle = q.trim().toLowerCase()
  const rows = users.filter((u) => u.username.toLowerCase().includes(needle) && (role === undefined || u.role === role) && (status === undefined || u.status === status))
  const open = search.user === undefined ? undefined : users.find((u) => u.id === search.user)
  const show = (id: string | undefined) => rewrite((prev) => ({ ...prev, tab: 'members', user: id }))
  const ask = (act: UserAct, user: TeamUser) => setAsked({ act, user })

  const columns: Column<TeamUser>[] = [
    {
      key: 'name',
      header: t('members.col.name'),
      primary: true,
      cell: (u) => (
        <span className="team-name">
          {u.username}
          {u.id === me ? <span className="team-quiet">{t('members.self')}</span> : null}
        </span>
      ),
    },
    { key: 'role', header: t('members.col.role'), cell: (u) => <RoleBadge role={u.role} /> },
    ...(narrow
      ? []
      : [
          {
            key: 'groups',
            header: t('members.col.groups'),
            cell: (u: TeamUser) =>
              u.groups.length === 0 ? (
                <Na />
              ) : (
                <span title={u.groups.join(', ')}>
                  <Joined items={u.groups.slice(0, SHOWN)} open={u.groups.length > SHOWN} />
                  {u.groups.length > SHOWN ? <span className="team-more tnum"> +{u.groups.length - SHOWN}</span> : null}
                </span>
              ),
          },
        ]),
    { key: 'status', header: t('members.col.status'), cell: (u) => <UserStatus user={u} /> },
    { key: 'act', header: <span className="sr-only">{t('members.col.act')}</span>, width: 56, className: 'team-acts', cell: (u) => (
        <RowMenu
          user={u}
          acts={actsOf(u, u.id === me)}
          onOpen={(button) => {
            setMenu({ user: u.id, button })
            show(u.id)
          }}
          focusSheet={() => {
            panel.current?.focus({ preventScroll: true })
            return panel.current !== null
          }}
          onAct={(act) => ask(act, u)}
          onTrigger={(el) => (opener.current = el)}
        />
      ) },
  ]
  return (
    <>
      <div className="team-bar-top">
        <Input className="team-search" type="search" prefix={<Search size={14} strokeWidth={2} aria-hidden="true" />} value={q} placeholder={t('members.search')} aria-label={t('members.search')} onChange={(e) => setQ(e.target.value)} />
        <FilterBar
          filters={[
            { key: 'role', label: t('members.col.role'), value: role, options: (['admin', 'member'] as const).map((value) => ({ value, label: t(`role.${value}`) })) },
            { key: 'status', label: t('members.col.status'), value: status, options: [{ value: 'active', label: t('members.active') }, { value: 'disabled', label: t('members.status.disabled') }] },
          ]}
          onChange={(key, value) => (key === 'role' ? setRole(value) : setStatus(value))}
        />
        <div className="team-new">
          <BrowserOnly>{t('browserOnly')}</BrowserOnly>
          <Button
            variant={open ? 'secondary' : 'primary'}
            size="sm"
            onClick={(e) => {
              opener.current = e.currentTarget
              setAsked('create')
            }}
          >
            <Plus size={14} strokeWidth={2} aria-hidden="true" />
            {t('members.new')}
          </Button>
        </div>
      </div>
      <StaleNote query={query} />
      {search.user !== undefined && open === undefined ? <p className="team-quiet">{t('members.gone')}</p> : null}
      <DataTable columns={columns} rows={rows} rowKey={idOf} rowId={idOf} resetScroll={false} rowLink={(u) => teamLink('members', { user: u.id })} rowClass={(u) => (u.id === open?.id ? 'is-selected' : u.status === 'disabled' ? 'team-off' : undefined)} empty={t('members.none')} label={t('members.label')} />
      {open ? (
        <UserSheet
          key={open.id}
          panel={panel}
          user={open}
          self={open.id === me}
          edits={drafts[open.id] ?? {}}
          onEdit={(e) => setDrafts((all) => ({ ...all, [open.id]: e === null ? {} : { ...all[open.id], ...e } }))}
          onSaved={(u) => put(u.id, u)}
          onAct={(act, from) => {
            opener.current = from
            ask(act, open)
          }}
          onClose={() => show(undefined)}
          returnFocus={() => (menu?.button.isConnected ? menu.button : rowLinkOf(open.id))}
        />
      ) : null}
      {asked !== null ? (
        <UserDialog
          key={asked === 'create' ? 'create' : `${asked.act}:${asked.user.id}`}
          act={asked === 'create' ? 'create' : asked.act}
          user={asked === 'create' ? null : asked.user}
          taken={users.map((u) => u.username)}
          onClose={() => setAsked(null)}
          onDone={(u) => {
            if (u) put(u.id, u)
            // The buttons of a user change with their status: the one pressed in the sheet is gone, and the sheet itself takes the focus.
            if (u && asked !== 'create' && u.status !== asked.user.status && panel.current?.contains(opener.current)) opener.current = panel.current
            setAsked(null)
            if (u && asked === 'create') show(u.id)
          }}
          returnFocus={() => (opener.current?.isConnected ? opener.current : panel.current)}
        />
      ) : null}
    </>
  )
}

function RowMenu({ user, acts, onOpen, focusSheet, onAct, onTrigger }: { user: TeamUser; acts: UserAct[]; onOpen: (button: HTMLElement) => void; /** Puts the focus into the sheet; false while none is open. */ focusSheet: () => boolean; onAct: (act: UserAct) => void; onTrigger: (el: HTMLElement) => void }) {
  const { t } = useTranslation(NS)
  const trigger = useRef<HTMLButtonElement>(null)
  // A dialog that a row opened has taken the focus; the closing menu leaves it there.
  const picked = useRef(false)
  /** The sheet may open before the menu has closed, or after: the focus ends in it either way. */
  const opened = useRef(false)
  const pick = (act: UserAct) => {
    picked.current = true
    if (trigger.current) onTrigger(trigger.current)
    onAct(act)
  }
  return (
    <Menu onOpenChange={(o) => o && (picked.current = opened.current = false)}>
      <MenuTrigger asChild>
        <Button ref={trigger} variant="ghost" size="xs" icon aria-label={t('members.acts', { name: user.username })}>
          <Ellipsis size={16} strokeWidth={2} aria-hidden="true" />
        </Button>
      </MenuTrigger>
      <MenuContent yieldFocus={() => picked.current || (opened.current && focusSheet())}>
        <MenuItem
          onSelect={() => {
            opened.current = true
            if (trigger.current) onOpen(trigger.current)
          }}
        >
          {t('members.open')}
        </MenuItem>
        <MenuSeparator />
        {acts.map((act) => (
          <MenuItem key={act} danger={act === 'disable'} onSelect={() => pick(act)}>
            {t(`user.${act}`)}
            {act === 'disable' ? null : (
              <span className="team-lock" title={t('browserOnly')}>
                <Lock size={13} strokeWidth={2} role="img" aria-label={t('browserOnly')} />
              </span>
            )}
          </MenuItem>
        ))}
      </MenuContent>
    </Menu>
  )
}

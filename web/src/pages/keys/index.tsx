import { useNavigate, useSearch } from '@tanstack/react-router'
import { Plus } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { KeyDisableDialog, KeyRotateDialog, KeySecretCard, keyTree, KeyTreeList, useGrants } from '../../components/keys'
import { NS_KEYS } from '../../components/keys/i18n'
import { Button } from '../../components/ui/button'
import { Select } from '../../components/ui/field'
import { isUsableFocusTarget } from '../../components/ui/overlay'
import { PageHeader } from '../../components/ui/page'
import { useCallsStats, useConfig, useTeamKey, useTeamKeys, type IssuedKey, type TeamKey } from '../../data'
import { useCompactShell } from '../../lib/narrow'
import { KEYS_GATE, useGate } from '../../runtime'
import { NS } from './i18n'
import { Inspector, type KeyAct } from './Inspector'
import './keys.css'
import { KeySheet, type SheetTarget } from './KeySheet'
import { Strip } from './Strip'

const LEDGER_GATE = { feature: 'ledger', permission: 'calls.read_all' } as const
const NO_KEYS: readonly TeamKey[] = []

export default function KeysPage() {
  const { t } = useTranslation(NS)
  // The page draws nothing and asks for nothing without the team: the block below holds every read.
  const team = useGate({ feature: 'team' })
  return useGate(KEYS_GATE) ? (
    <Workspace />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.keys')} />
      <EmptyLine framed>{t(team ? 'gate.forbidden' : 'gate.teamOff')}</EmptyLine>
    </div>
  )
}

function Workspace() {
  const { t } = useTranslation(NS)
  const { t: k } = useTranslation(NS_KEYS)
  const search = useSearch({ from: '/keys' })
  const navigate = useNavigate()
  const compact = useCompactShell()
  const ledger = useGate(LEDGER_GATE)
  const { owner, include_archived: archived } = search
  const list = useTeamKeys({ owner, include_archived: archived })
  const config = useConfig()
  const grants = useGrants()
  const stats = useCallsStats({ dimension: 'key_id', period: '7d' }, { enabled: ledger })
  const calls = useMemo(() => (ledger && stats.data ? new Map((stats.data.groups ?? []).flatMap((g) => (g.key === null ? [] : [[g.key, g.calls] as const]))) : undefined), [ledger, stats.data])

  const [issued, setIssued] = useState<IssuedKey | null>(null)
  const [sheet, setSheet] = useState<SheetTarget | null>(null)
  const [asked, setAsked] = useState<{ act: 'rotate' | 'disable'; key: TeamKey } | null>(null)
  const opener = useRef<HTMLElement | null>(null)
  const inspector = useRef<HTMLElement>(null)

  const keys = list.data?.keys ?? NO_KEYS
  const first = keyTree(keys)[0]?.key.id
  const selectedId = search.key ?? first ?? null
  useEffect(() => {
    if (search.key === undefined && first !== undefined) void navigate({ to: '/keys', search: (s) => ({ ...s, key: first }), replace: true, resetScroll: false })
  }, [search.key, first, navigate])

  const listed = keys.find((x) => x.id === selectedId)
  // A key the list leaves out (archived, another owner's) is read by its ID, and those derived from it by its owner.
  const one = useTeamKey(selectedId ?? '', { enabled: list.data !== undefined && listed === undefined })
  const fresh = issued !== null && issued.item.id === selectedId ? issued.item : undefined
  const selected = listed ?? (one.data?.id === selectedId ? one.data : undefined) ?? fresh
  const kin = useTeamKeys({ owner: selected?.owner_id }, { enabled: selected !== undefined && listed === undefined })
  const near = listed ? keys : (kin.data?.keys ?? NO_KEYS)
  const parentId = selected?.parent_id ?? ''
  const nearParent = near.find((x) => x.id === parentId)
  const farParent = useTeamKey(parentId, { enabled: nearParent === undefined && selected !== undefined })
  const parent = nearParent ?? (parentId !== '' && farParent.data?.id === parentId ? farParent.data : null)
  const childrenOf = (id: string) => near.filter((x) => x.parent_id === id && x.status === 'active').length

  // The plaintext goes with the key it was shown for: another key chosen, by a press or by the address, or the same one rotated since.
  const [at, setAt] = useState(search.key)
  if (at !== search.key) {
    setAt(search.key)
    if (issued !== null && issued.item.id !== search.key) setIssued(null)
    if (sheet !== null && sheet.mode !== 'create') setSheet(null)
  }
  if (issued !== null && fresh !== undefined && selected !== undefined && !issued.key.startsWith(selected.prefix)) setIssued(null)

  const go = (next: { key?: string; owner?: string; include_archived?: boolean }) => void navigate({ to: '/keys', search: next, resetScroll: false })
  const select = (key: TeamKey) => {
    if (key.id !== selectedId) setIssued(null)
    go({ ...search, key: key.id })
    if (compact) inspector.current?.scrollIntoView?.({ block: 'start' })
  }
  const openCreate = (from: HTMLElement) => {
    opener.current = from
    setSheet({ mode: 'create' })
  }
  const act = (kind: KeyAct, from: HTMLElement) => {
    if (selected === undefined) return
    opener.current = from
    if (kind === 'derive') setSheet({ mode: 'derive', base: selected })
    else if (kind === 'adjust') setSheet({ mode: 'adjust', base: selected, parent })
    else setAsked({ act: kind, key: selected })
  }
  const returnFocus = () => (opener.current && isUsableFocusTarget(opener.current) ? opener.current : inspector.current)
  /** The button that asked goes with the key's access, so the panel around it takes the focus. */
  const onDisabled = () => {
    opener.current = inspector.current
    setIssued(null)
  }
  const dismissIssued = () => {
    setIssued(null)
    returnFocus()?.focus({ preventScroll: true })
  }
  const onIssued = (next: IssuedKey) => {
    setSheet(null)
    setIssued(next)
    // Another owner's list would not hold the new key.
    go({ ...search, key: next.item.id, owner: owner === undefined || owner === next.item.owner_id ? owner : undefined })
  }

  const people = grants.users ?? []
  const fixed = config.data ? (config.data.keys ?? []).filter((x) => x.origin === 'config').length : 0

  return (
    <div className="page keys-page">
      <PageHeader
        title={t('nav.keys')}
        actions={
          <>
            <Select className="keys-owner" aria-label={t('owner.label')} value={owner ?? ''} onChange={(e) => go({ include_archived: archived, owner: e.target.value || undefined })}>
              <option value="">{t('owner.all')}</option>
              {owner !== undefined && !people.some((u) => u.id === owner) ? <option value={owner}>{owner}</option> : null}
              {people.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.status === 'active' ? u.username : t('owner.off', { name: u.username })}
                </option>
              ))}
            </Select>
            <span className="keys-new">
              <BrowserOnly>{t('browserOnly')}</BrowserOnly>
              <Button variant={issued === null && sheet === null ? 'primary' : 'secondary'} onClick={(e) => openCreate(e.currentTarget)}>
                <Plus size={14} strokeWidth={2} aria-hidden="true" />
                {k('form.title.create')}
              </Button>
            </span>
          </>
        }
      />
      {list.data === undefined ? (
        <DataState query={list} framed />
      ) : (
        <>
          <StaleNote query={list} />
          <Strip keys={keys} fixed={owner === undefined ? fixed : null} ledger={ledger} stats={stats} calls={calls} />
          <div className="keys-md">
            <section className="keys-md__list" aria-label={t('list')}>
              <KeyTreeList keys={keys} selected={selectedId} onSelect={select} calls={calls} showOwner archived={archived ?? false} onArchivedChange={(on) => go({ ...search, include_archived: on ? true : undefined })} />
            </section>
            <section className="keys-insp" ref={inspector} tabIndex={-1} aria-label={t('detail.label')}>
              <div className="keys-insp__body">
                {issued !== null && fresh !== undefined ? <KeySecretCard key={issued.item.id} name={issued.item.name} secret={issued.key} onDismiss={dismissIssued} /> : null}
                {selected ? (
                  <Inspector item={selected} parent={parent} parentQuery={farParent} activeChildren={listed || kin.data ? childrenOf(selected.id) : null} grants={grants} ledger={ledger} search={{ owner, include_archived: archived }} onAct={act} />
                ) : selectedId === null ? (
                  <div className="keys-none">
                    <p className="keys-none__text">{t(owner === undefined ? 'none.text' : 'none.owner')}</p>
                    <Button variant="secondary" onClick={(e) => openCreate(e.currentTarget)}>
                      {t('none.create')}
                    </Button>
                    <BrowserOnly>{t('browserOnly')}</BrowserOnly>
                  </div>
                ) : (
                  <DataState query={one} />
                )}
              </div>
            </section>
          </div>
        </>
      )}
      {sheet ? <KeySheet key={sheet.mode} target={sheet} owner={owner} onClose={() => setSheet(null)} onIssued={onIssued} returnFocus={returnFocus} /> : null}
      <KeyRotateDialog scope="admin" target={asked?.act === 'rotate' ? asked.key : null} onClose={() => setAsked(null)} returnFocus={returnFocus} />
      <KeyDisableDialog scope="admin" target={asked?.act === 'disable' ? asked.key : null} activeChildren={asked ? childrenOf(asked.key.id) : 0} onDisabled={onDisabled} onClose={() => setAsked(null)} returnFocus={returnFocus} />
    </div>
  )
}

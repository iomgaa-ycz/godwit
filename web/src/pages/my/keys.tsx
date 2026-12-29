import { useNavigate, useRouterState, useSearch } from '@tanstack/react-router'
import { Ban, Pencil, Plus, RotateCw } from 'lucide-react'
import { useCallback, useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { EmptyLine } from '../../components/blocks/EmptyLine'
import { useRewriteSearch } from '../../components/blocks/PageTabs'
import { KeyAccessForm, KeyDisableDialog, KeyFact, KeyRotateDialog, KeyScopeSummary, KeySecretCard, KeyStatus, keyTree, KeyTreeList, type KeyChoices } from '../../components/keys'
import { NS_KEYS } from '../../components/keys/i18n'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button } from '../../components/ui/button'
import { CopyButton } from '../../components/ui/copy-button'
import { Note } from '../../components/ui/note'
import { isUsableFocusTarget } from '../../components/ui/overlay'
import { PageHeader } from '../../components/ui/page'
import { createMyKey, deriveMyKey, narrowMyKey, toMyStatsQuery, useMyCallsStats, useMyKey, useMyKeys, useMyProjects, useMySources, useTeamWrite, type IssuedMyKey, type KeyAccessFields, type MyKeyDetail } from '../../data'
import { fmtInt, fmtWhole } from '../../lib/format'
import { myCallsLink, myKeysLink, myProjectLink } from '../../lib/links'
import { useCompactShell } from '../../lib/narrow'
import { MY_KEYS_GATE, useGate, useHasFeature } from '../../runtime'
import { MAX_ACTIVE_CHILDREN, MAX_ACTIVE_KEYS, useOwnLedger } from './data'
import { NS } from './i18n'
import './my.css'

type Draft = { mode: 'create' } | { mode: 'derive' | 'narrow'; key: MyKeyDetail; parent: MyKeyDetail | null }
type Act = 'derive' | 'rotate' | 'narrow' | 'disable'
const NONE: readonly MyKeyDetail[] = []
const OFF_ID = 'my-keys-off'

/** `/my/keys` 我的 Keys: the user's own keys, what each may do, and issuing, narrowing and ending them. */
export default function MyKeysPage() {
  const { t } = useTranslation(NS)
  return useGate(MY_KEYS_GATE) ? (
    <Workspace />
  ) : (
    <div className="page">
      <PageHeader title={t('nav.myKeys')} />
      <EmptyLine framed>{t('gate.forbidden')}</EmptyLine>
    </div>
  )
}

/** What the user may give a key: their own projects and the accounts granted to them, nothing of the pool beyond. */
function useOwnChoices() {
  const projects = useMyProjects()
  const sources = useMySources()
  const choices = useMemo<KeyChoices | null>(() => {
    if (!projects.data || !sources.data) return null
    const all = sources.data.sources
    return {
      projects: projects.data.projects.map((p) => p.name),
      models: [...new Set(all.flatMap((s) => s.models))].sort(),
      source_tags: [...new Set(all.flatMap((s) => s.matched_source_tags))].sort(),
      accounts: all.map((s) => ({ id: s.id, source_tags: s.matched_source_tags })),
    }
  }, [projects.data, sources.data])
  return { choices, query: projects.data ? sources : projects }
}

/** The form of a new, a derived or a narrowed key. The plaintext an answer brings is handed on and dropped here at once. */
function Compose({ draft, onIssued, onDone }: { draft: Draft; onIssued: (key: IssuedMyKey) => void; onDone: () => void }) {
  const { t: k } = useTranslation(NS_KEYS)
  const { choices, query } = useOwnChoices()
  const [create, creating, forgetCreated] = useTeamWrite<Parameters<typeof createMyKey>, IssuedMyKey>('my_key', createMyKey)
  const [derive, deriving, forgetDerived] = useTeamWrite<Parameters<typeof deriveMyKey>, IssuedMyKey>('my_key', deriveMyKey)
  const [narrow, narrowing] = useTeamWrite<Parameters<typeof narrowMyKey>, Awaited<ReturnType<typeof narrowMyKey>>>('my_key', narrowMyKey)
  const submit = async (access: KeyAccessFields, name: string) => {
    if (draft.mode === 'narrow') {
      if ((await narrow({ ...access, id: draft.key.id })) !== null) onDone()
      return
    }
    const issued = draft.mode === 'create' ? await create({ ...access, name }) : await derive({ ...access, name, parent_id: draft.key.id })
    if (issued === null) return
    forgetCreated()
    forgetDerived()
    onIssued(issued)
  }
  const form = { choices: choices as KeyChoices, onSubmit: (access: KeyAccessFields, name: string) => void submit(access, name), onCancel: onDone }
  return (
    <section className="my-compose" aria-label={k(`form.title.${draft.mode}`)}>
      <h2 className="keys-insp__name">{k(`form.title.${draft.mode}`)}</h2>
      {choices === null ? (
        <>
          <DataState query={query} />
          <div>
            <Button variant="secondary" size="sm" onClick={onDone}>
              {k('cancel')}
            </Button>
          </div>
        </>
      ) : draft.mode === 'create' ? (
        <KeyAccessForm {...form} mode="create" scope="member" state={creating} />
      ) : draft.mode === 'derive' ? (
        <KeyAccessForm {...form} mode="derive" scope="member" base={draft.key} state={deriving} />
      ) : (
        <KeyAccessForm {...form} mode="narrow" scope="member" base={draft.key} parent={draft.parent} state={narrowing} />
      )}
      {choices !== null ? <StaleNote query={query} /> : null}
    </section>
  )
}

/** What may be done to a key. Issuing and access belong to the browser's session and carry the lock; disabling does not. */
function Acts({ item, activeChildren, canIssue, onAct }: { item: MyKeyDetail; activeChildren: number; /** False while the gateway does not take the keys it issues. */ canIssue: boolean; onAct: (act: Act, opener: HTMLElement) => void }) {
  const { t } = useTranslation(NS)
  const hintId = useId()
  if (item.status === 'disabled') return <p className="keys-note">{t('keys.archivedNote')}</p>
  const active = item.status === 'active'
  const root = item.parent_id === null
  const full = root && activeChildren >= MAX_ACTIVE_CHILDREN
  const hint = !active ? t('keys.expired') : full ? t('keys.childFull', { max: MAX_ACTIVE_CHILDREN }) : null
  const button = (act: Act, icon: ReactNode, enabled = true) => (
    <Button variant="secondary" size="sm" disabled={!enabled} aria-describedby={enabled ? undefined : !canIssue ? OFF_ID : hint === null ? undefined : hintId} onClick={(e) => onAct(act, e.currentTarget)}>
      {icon}
      {t(`keys.${act}`)}
    </Button>
  )
  return (
    <div className="keys-acts">
      <div className="keys-acts__row">
        <div className="keys-acts__session" role="group" aria-label={t('keys.session')}>
          {root ? button('derive', <Plus size={14} strokeWidth={2} aria-hidden="true" />, active && !full && canIssue) : null}
          {button('rotate', <RotateCw size={14} strokeWidth={2} aria-hidden="true" />, active && canIssue)}
          {button('narrow', <Pencil size={14} strokeWidth={2} aria-hidden="true" />)}
          <BrowserOnly>{t('browserOnly')}</BrowserOnly>
        </div>
        <Button variant="tertiary" size="sm" className="keys-acts__stop" onClick={(e) => onAct('disable', e.currentTarget)}>
          <Ban size={14} strokeWidth={2} aria-hidden="true" />
          {t('keys.disable')}
        </Button>
      </div>
      {hint ? (
        <p id={hintId} className="keys-note">
          {hint}
        </p>
      ) : null}
    </div>
  )
}

function Inspector({ item, parent, activeChildren, canIssue, calls, onAct }: { item: MyKeyDetail; parent: MyKeyDetail | null; activeChildren: number; canIssue: boolean; calls: number | null; onAct: (act: Act, opener: HTMLElement) => void }) {
  const { t, i18n } = useTranslation(NS)
  return (
    <>
      <header className="keys-insp__head">
        <div className="keys-insp__title">
          <h2 className="keys-insp__name">{item.name}</h2>
          <KeyStatus status={item.status} />
        </div>
        <p className="keys-insp__ids">
          <span className="keys-insp__id mono">{item.id}</span>
          <CopyButton text={item.id} label={t('keys.copyId')} />
          {item.parent_id === null ? (
            <span className="keys-insp__children tnum">
              {t('keys.childQuota')} {`${activeChildren} / ${MAX_ACTIVE_CHILDREN}`}
            </span>
          ) : null}
        </p>
      </header>
      <Acts item={item} activeChildren={activeChildren} canIssue={canIssue} onAct={onAct} />
      <dl className="keys-facts">
        {item.parent_id === null ? null : (
          <KeyFact label={t('keys.parent')}>
            <AppLinkTo link={myKeysLink(item.parent_id)} className="link" resetScroll={false}>
              {parent?.name ?? item.parent_id}
            </AppLinkTo>
          </KeyFact>
        )}
        <KeyFact label={t('keys.created')}>
          <span className="tnum">{fmtWhole(item.created_at)}</span>
        </KeyFact>
        {item.archived_at === null ? null : (
          <KeyFact label={t('keys.archivedAt')}>
            <span className="tnum">{fmtWhole(item.archived_at)}</span>
          </KeyFact>
        )}
        {calls === null ? null : (
          <KeyFact label={t('keys.calls')}>
            <span className="tnum">{fmtInt(calls, i18n.language)}</span>
          </KeyFact>
        )}
      </dl>
      <KeyScopeSummary item={item} parent={parent} projectLink={myProjectLink} />
      {calls === null ? null : (
        <AppLinkTo link={myCallsLink({ key_id: item.id, period: '7d' })} className="link keys-insp__more">
          {t('keys.seeCalls')}
        </AppLinkTo>
      )}
    </>
  )
}

function Workspace() {
  const { t, i18n } = useTranslation(NS)
  const lang = i18n.language
  const search = useSearch({ from: '/my/keys' })
  const navigate = useNavigate()
  const rewrite = useRewriteSearch()
  const compact = useCompactShell()
  const ledger = useOwnLedger()
  // Without the team the gateway keeps the keys and answers none of them: a new plaintext would not work.
  const canIssue = useHasFeature('team')
  const archived = search.include_archived ?? false
  const list = useMyKeys({ include_archived: archived })
  const stats = useMyCallsStats(toMyStatsQuery({ period: '7d', dimension: 'key_id' }), { enabled: ledger })
  const calls = useMemo(() => (ledger && stats.data ? new Map((stats.data.groups ?? []).flatMap((g) => (g.key === null ? [] : [[g.key, g.calls] as const]))) : undefined), [ledger, stats.data])

  // The home page's "new key" opens this one with the form; the wish is spent at once, so that a reload is only a reload.
  const wished = useRouterState({ select: (s) => (s.location.state as { create?: unknown }).create === true })
  const [draft, setDraft] = useState<Draft | null>(wished && canIssue ? { mode: 'create' } : null)
  useEffect(() => {
    if (wished) rewrite((prev) => prev)
  }, [wished, rewrite])

  const [issued, setIssued] = useState<IssuedMyKey | null>(null)
  const [asked, setAsked] = useState<{ act: 'rotate' | 'disable'; key: MyKeyDetail } | null>(null)
  const opener = useRef<HTMLElement | null>(null)
  const inspector = useRef<HTMLElement>(null)

  const keys = list.data?.keys ?? NONE
  const active = keys.filter((x) => x.status === 'active')
  const tree = keyTree(keys)
  const first = tree.find(({ key }) => key.status === 'active') ?? tree[0]
  const selectedId = search.key ?? first?.key.id ?? null
  const listed = keys.find((x) => x.id === selectedId)
  const one = useMyKey(selectedId ?? '', { enabled: list.data !== undefined && listed === undefined && selectedId !== null })
  const fresh = issued !== null && issued.item.id === selectedId ? issued.item : undefined
  const selected = listed ?? (one.data?.id === selectedId ? one.data : undefined) ?? fresh
  const parentId = selected?.parent_id ?? null
  const near = parentId === null ? undefined : keys.find((x) => x.id === parentId)
  const far = useMyKey(parentId ?? '', { enabled: parentId !== null && near === undefined })
  const parent = near ?? (parentId !== null && far.data?.id === parentId ? far.data : null)
  const childrenOf = (id: string) => active.filter((x) => x.parent_id === id).length

  // The plaintext goes with the key it was shown for: another key in the address, by whatever way, wipes it.
  const [at, setAt] = useState(search.key)
  if (at !== search.key) {
    setAt(search.key)
    if (issued !== null && issued.item.id !== search.key) setIssued(null)
    if (draft !== null && draft.mode !== 'create') setDraft(null)
  }
  const forget = useCallback(() => setIssued(null), [])

  const go = (next: { key?: string; include_archived?: boolean }) => void navigate({ to: '/my/keys', search: next, resetScroll: false })
  const select = (key: MyKeyDetail) => {
    if (key.id !== issued?.item.id) forget()
    setDraft(null)
    go({ ...search, key: key.id })
    if (compact) inspector.current?.scrollIntoView?.({ block: 'start' })
  }
  const openCreate = (from: HTMLElement) => {
    opener.current = from
    forget()
    setDraft({ mode: 'create' })
    if (compact) inspector.current?.scrollIntoView?.({ block: 'start' })
  }
  const act = (kind: Act, from: HTMLElement) => {
    if (selected === undefined) return
    opener.current = from
    forget()
    if (kind === 'derive' || kind === 'narrow') setDraft({ mode: kind, key: selected, parent })
    else setAsked({ act: kind, key: selected })
  }
  const returnFocus = () => (opener.current && isUsableFocusTarget(opener.current) ? opener.current : inspector.current)
  /** The button that asked goes with the key, so the panel around it takes the focus. */
  const onDisabled = () => {
    opener.current = inspector.current
    forget()
  }
  const dismissIssued = () => {
    forget()
    returnFocus()?.focus({ preventScroll: true })
  }
  const closeDraft = () => {
    setDraft(null)
    returnFocus()?.focus({ preventScroll: true })
  }
  const onIssued = (next: IssuedMyKey) => {
    setDraft(null)
    setIssued(next)
    go({ ...search, key: next.item.id })
  }

  const full = active.length >= MAX_ACTIVE_KEYS

  return (
    <div className="page keys-page">
      <PageHeader
        title={t('nav.myKeys')}
        actions={
          <span className="my-new">
            <BrowserOnly>{t('browserOnly')}</BrowserOnly>
            <Button variant={draft !== null || issued !== null ? 'secondary' : 'primary'} disabled={full || !canIssue} aria-describedby={canIssue ? undefined : OFF_ID} onClick={(e) => openCreate(e.currentTarget)}>
              <Plus size={14} strokeWidth={2} aria-hidden="true" />
              {t('keys.create')}
            </Button>
          </span>
        }
      />
      {canIssue ? null : (
        <div id={OFF_ID}>
          <Note>{t('keys.storeOff')}</Note>
        </div>
      )}
      {list.data === undefined ? (
        <DataState query={list} framed />
      ) : (
        <>
          <StaleNote query={list} />
          <section className="my-strip-line" aria-label={t('keys.quota')}>
            <div className="my-quota">
              <span className="my-quota__num tnum">{`${fmtInt(active.length, lang)} / ${MAX_ACTIVE_KEYS}`}</span>
              <span className="my-note">{t('keys.quota')}</span>
            </div>
            {full ? <p className="my-note">{t('keys.full', { max: MAX_ACTIVE_KEYS })}</p> : null}
          </section>
          {ledger ? <StaleNote query={stats} /> : null}
          <div className="keys-md">
            <section className="keys-md__list" aria-label={t('keys.list')}>
              <KeyTreeList keys={keys} selected={selectedId} onSelect={select} calls={calls} showOwner={false} archived={archived} onArchivedChange={(on) => go({ ...search, include_archived: on ? true : undefined })} />
            </section>
            <section className="keys-insp" ref={inspector} tabIndex={-1} aria-label={t('keys.inspector')}>
              <div className="keys-insp__body">
                {issued !== null && fresh !== undefined ? <KeySecretCard key={issued.item.id} name={issued.item.name} secret={issued.key} onDismiss={dismissIssued} /> : null}
                {draft !== null ? (
                  <Compose key={`${draft.mode} ${draft.mode === 'create' ? '' : draft.key.id}`} draft={draft} onIssued={onIssued} onDone={closeDraft} />
                ) : selected ? (
                  <Inspector item={selected} parent={parent} activeChildren={childrenOf(selected.id)} canIssue={canIssue} calls={calls ? (calls.get(selected.id) ?? 0) : null} onAct={act} />
                ) : selectedId === null ? (
                  <p className="my-note">{t(canIssue ? 'keys.none' : 'keys.noneStored')}</p>
                ) : (
                  <DataState query={one} />
                )}
              </div>
            </section>
          </div>
        </>
      )}
      <KeyRotateDialog scope="member" target={asked?.act === 'rotate' ? asked.key : null} onClose={() => setAsked(null)} returnFocus={returnFocus} />
      <KeyDisableDialog scope="member" target={asked?.act === 'disable' ? asked.key : null} activeChildren={asked ? childrenOf(asked.key.id) : 0} onDisabled={onDisabled} onClose={() => setAsked(null)} returnFocus={returnFocus} />
    </div>
  )
}

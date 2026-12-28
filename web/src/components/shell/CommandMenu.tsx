import * as D from '@radix-ui/react-dialog'
import { useNavigate, useRouter } from '@tanstack/react-router'
import { CornerDownLeft, FileText, Folder, KeyRound, LayoutList, LoaderCircle, Search, Server, type LucideIcon } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { accountLink, callLink, linkTo, projectLink, settingsLink, type AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { blockKey, pagesProvided, readCall, useAccounts, useCallsStats, useConfig, useStatus, type CallDetail } from '../../data'
import { parseReference } from '../../data/views/call'
import { StateLabel } from '../data/StateLabel'
import { setCommandOverlayActive, suppressRepeatEnterUntilKeyUp, useReturnFocus } from '../ui/overlay'
import { useHasFeature, useHasPermission, useSlotItems } from '../../runtime'
import { navProvided, type NavKey } from './nav'

type Group = 'calls' | 'projects' | 'accounts' | 'keys' | 'pages'

const GROUPS: Group[] = ['calls', 'projects', 'accounts', 'keys', 'pages']

const ICONS: Record<Group, LucideIcon> = { calls: FileText, projects: Folder, accounts: Server, keys: KeyRound, pages: LayoutList }

interface Item {
  id: string
  group: Group
  label: string
  mono?: boolean
  keywords: string
  aside?: ReactNode
  pinned?: boolean
  link: AppLink
}

/** A typed ID is looked up once the typing pauses, not at every digit. */
const LOOKUP_PAUSE_MS = 300

/** ⌘K / "/" search: projects, accounts, keys and the pages; a call ID (alone or with `@` and its process start) is looked up and opens its call by the identity the answer gives. */
export function CommandMenu({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const router = useRouter()
  const [q, setQ] = useState('')
  const [sel, setSel] = useState(0)
  const [lookup, setLookup] = useState<{ needle: string; call: CallDetail | null; error: unknown } | null>(null)
  const navigated = useRef(false)
  const baseCloseAutoFocus = useReturnFocus(open, undefined, '.cmd')
  useEffect(() => {
    setCommandOverlayActive(open)
    return () => {
      if (open) setCommandOverlayActive(false)
    }
  }, [open])
  const onCloseAutoFocus = (e: Event) => {
    if (navigated.current) {
      navigated.current = false
      e.preventDefault()
      return
    }
    baseCloseAutoFocus(e)
  }
  const navSlots = useSlotItems('nav')
  const hasLedger = useHasFeature('ledger')
  const canReadCalls = useHasPermission('calls.read_all')
  const canReadProjects = useHasPermission('projects.read_all')
  const accounts = useAccounts({ enabled: open }).data?.accounts
  const keys = useConfig({ enabled: open }).data?.keys
  const projectStats = useCallsStats({ dimension: 'project', period: '30d' }, { enabled: open && canReadProjects })
  const running = useStatus({ enabled: open }).data?.running_projects
  const needle = q.trim()
  const ref = parseReference(needle)
  const canLookupCall = pagesProvided.call && hasLedger && canReadCalls
  const found = canLookupCall && lookup?.needle === needle ? lookup.call : null
  const lookupError = canLookupCall && lookup?.needle === needle ? lookup.error : null
  const looking = canLookupCall && ref.ok && lookup?.needle !== needle

  useEffect(() => {
    if (!open || !canLookupCall || !ref.ok) return
    const controller = new AbortController()
    const wait = setTimeout(() => {
      readCall(needle, { signal: controller.signal }).then(
        (call) => {
          if (!controller.signal.aborted) setLookup({ needle, call, error: null })
        },
        (error: unknown) => {
          if (!controller.signal.aborted) setLookup({ needle, call: null, error })
        },
      )
    }, LOOKUP_PAUSE_MS)
    return () => {
      clearTimeout(wait)
      controller.abort()
    }
  }, [open, canLookupCall, needle, ref.ok])

  const items = useMemo<Item[]>(() => {
    const out: Item[] = []
    if (canLookupCall && found) {
      out.push({ id: `c-${found.id}`, group: 'calls', label: t('command.openCall', { id: found.id }), keywords: needle, pinned: true, link: callLink(found.id, found.process_start) })
    }
    const names = new Set<string>([
      ...(canReadProjects && hasLedger ? (running ?? []) : []),
      ...(canReadProjects && hasLedger ? (projectStats.data?.groups ?? []).map((g) => g.key).filter((k): k is string => k !== null && k !== 'none') : []),
    ])
    if (pagesProvided.project && canReadProjects && hasLedger) for (const name of [...names].sort()) out.push({ id: `p-${name}`, group: 'projects', label: name, mono: false, keywords: 'project', link: projectLink(name) })
    for (const a of accounts ?? []) {
      out.push({ id: `a-${a.id}`, group: 'accounts', label: a.id, mono: true, keywords: `${a.preset ?? ''} ${a.models.join(' ')}`, aside: a.state !== 'normal' ? <StateLabel state={a.state} reason={a.state_reason} compact /> : undefined, link: accountLink(a.id) })
    }
    // Two auth plugins may list the same key ID; the settings table is one place, so the menu has one row.
    for (const k of new Map((keys ?? []).map((key) => [key.id, key])).values()) out.push({ id: `k-${k.id}`, group: 'keys', label: k.id, mono: true, keywords: `${k.projects.join(' ')} key`, link: settingsLink('keys') })
    for (const slot of navSlots) {
      if (navProvided(slot.id as NavKey)) {
        out.push({ id: `n-${slot.id}`, group: 'pages', label: t(slot.labelKey), keywords: `${slot.id} ${slot.to}`, link: linkTo(slot.to, {}, undefined, {}) })
      }
    }
    return out
  }, [needle, accounts, keys, found, running, projectStats.data, navSlots, canLookupCall, canReadProjects, hasLedger, t])

  const ordered = useMemo(() => {
    const needle = q.trim().toLowerCase()
    const list = needle ? items.filter((i) => i.pinned || i.label.toLowerCase().includes(needle) || i.keywords.toLowerCase().includes(needle)) : items
    const groups: Group[] = GROUPS
    return groups.flatMap((g) => list.filter((i) => i.group === g))
  }, [items, q])

  const close = () => {
    setCommandOverlayActive(false)
    onOpenChange(false)
    setQ('')
    setSel(0)
  }

  const go = (link: AppLink, fromKeyboard = false) => {
    const target = { to: link.to, params: link.params, search: link.search } as unknown as Parameters<typeof navigate>[0]
    const nextLoc = router.buildLocation(target)
    const curLoc = router.state.location
    const sameLocation =
      nextLoc.pathname === curLoc.pathname &&
      nextLoc.searchStr === curLoc.searchStr &&
      nextLoc.hash === curLoc.hash
    navigated.current = !sameLocation
    if (sameLocation && fromKeyboard) suppressRepeatEnterUntilKeyUp()
    if (!sameLocation) {
      void navigate(target)
    }
    close()
  }

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setSel((s) => Math.max(0, Math.min(ordered.length - 1, s + 1)))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setSel((s) => Math.max(0, s - 1))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (e.repeat) return
      const it = ordered[sel]
      if (it) go(it.link, true)
    }
  }

  return (
    <D.Root
      open={open}
      onOpenChange={(o) => {
        setCommandOverlayActive(o)
        onOpenChange(o)
        if (!o) setQ('')
        setSel(0)
      }}
    >
      <D.Portal>
        <D.Overlay className="cmd-overlay" />
        <D.Content className="cmd" aria-describedby={undefined} onCloseAutoFocus={onCloseAutoFocus}>
          <D.Title className="sr-only">{t('command.title')}</D.Title>
          <div className="cmd__input">
            <Search size={16} strokeWidth={2} aria-hidden="true" />
            <input
              autoFocus
              value={q}
              placeholder={t('command.placeholder')}
              onChange={(e) => {
                setQ(e.target.value)
                setSel(0)
              }}
              onKeyDown={onKey}
              aria-label={t('command.placeholder')}
              role="combobox"
              aria-expanded="true"
              aria-controls="cmd-list"
              aria-activedescendant={ordered[sel] ? `cmd-${ordered[sel].id}` : undefined}
            />
          </div>
          <div className="cmd__list" id="cmd-list" role="listbox">
            {looking ? (
              <p className="cmd__looking" role="status">
                <LoaderCircle size={16} strokeWidth={2} aria-hidden="true" />
                {t('command.looking')}
              </p>
            ) : null}
            {ordered.length === 0 && !looking ? <p className="cmd__empty">{lookupError ? t(blockKey(lookupError), { defaultValue: t('data.failed') }) : ref.ok || needle === '' || !/^\d/.test(needle) ? t('command.empty', { q }) : t('command.badCall')}</p> : null}
            {GROUPS.map((g) => {
              const rows = ordered.filter((i) => i.group === g)
              if (!rows.length) return null
              const Icon = ICONS[g]
              return (
                <div key={g} className="cmd__group" role="group" aria-label={t(`command.${g}`)}>
                  <div className="cmd__group-label">{t(`command.${g}`)}</div>
                  {rows.map((item) => {
                    const idx = ordered.indexOf(item)
                    return (
                      <div
                        key={item.id}
                        id={`cmd-${item.id}`}
                        role="option"
                        aria-selected={idx === sel}
                        className={idx === sel ? 'cmd__item is-sel' : 'cmd__item'}
                        onPointerMove={() => setSel(idx)}
                        onClick={() => go(item.link)}
                      >
                        <Icon size={16} strokeWidth={2} className="cmd__icon" aria-hidden="true" />
                        <span className={['cmd__label', item.mono ? monoClass(item.label) : undefined].filter(Boolean).join(' ')}>{item.label}</span>
                        <span className="cmd__spacer" />
                        {item.aside}
                        {idx === sel ? <CornerDownLeft size={14} strokeWidth={2} className="cmd__enter" aria-hidden="true" /> : null}
                      </div>
                    )
                  })}
                </div>
              )
            })}
          </div>
          <div className="cmd__foot">
            {projectStats.isError ? <span className="cmd__scope">{t('command.scope')}</span> : null}
            {t('command.hint')}
          </div>
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}

import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router'
import { ChevronUp, KeyRound, Languages, LockKeyhole, LogOut, Monitor, Moon, Search, Settings, ShieldCheck, Sun, UserRound } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { isMemberPath, isShelllessPath, MEMBER_HOME } from '../../app/session'
import { setTheme, useTheme, type ThemeChoice } from '../../app/theme'
import { setLang, type Lang } from '../../i18n'
import { fmtInt } from '../../lib/format'
import { pagesProvided, signOut, useSession, useStatus } from '../../data'
import { useCompactShell } from '../../lib/narrow'
import { registerConsoleModules } from '../../modules/register'
import { ConsoleRuntimeProvider, SlotOutlet, useCapabilityState, useHasPermission, useIsMember, useOptionalRuntime, useSlotItems, type NavGroupId, type NavSlotItem } from '../../runtime'
import { AccountPanels } from '../account/AccountPanels'
import { EmptyLine } from '../blocks/EmptyLine'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import { Kbd } from '../ui/kbd'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuRadioGroup, MenuRadioItem, MenuSeparator, MenuTrigger } from '../ui/menu'
import { ignoreRepeatEnter, prepareCommandOverlayOpen, setCommandOverlayActive } from '../ui/overlay'
import { Tooltip } from '../ui/tooltip'
import { CodexLoginHost } from '../data/AccountAction'
import { EventSheetHost } from '../events/EventSheet'
import { accountStore, openAccountPanel } from './accountHost'
import { useAhead } from './ahead'
import { CommandMenu } from './CommandMenu'
import { navKeyOf, navProvided, type NavKey } from './nav'
import { SessionBanner } from './SessionBanner'
import { Wordmark } from './Wordmark'

const STATUS_POLL_MS = 15_000

const MAIN_GROUPS: readonly NavGroupId[] = ['runtime', 'supply', 'usage', 'member']

export function AppShell() {
  const existingRuntime = useOptionalRuntime()
  if (!existingRuntime) {
    return (
      <ConsoleRuntimeProvider registerModules={registerConsoleModules}>
        <AppShellInner />
      </ConsoleRuntimeProvider>
    )
  }
  return <AppShellInner />
}

function AppShellInner() {
  const [cmdOpen, setCmdOpen] = useState(false)
  const cmdOpenRef = useRef(false)
  const { t } = useTranslation()
  const path = useRouterState({ select: (s) => s.location.pathname })
  const session = useSession()
  const capabilities = useCapabilityState()
  // A gateway not set up yet or a password that has to change first: no page of the console is drawn, not even on the way to the page that asks for it.
  const gated = session.phase === 'uninitialized' || capabilities?.must_change_password === true
  const shellless = isShelllessPath(path)
  // A role that changed while a page of the administrator's was open: the page goes at once, and the address follows it.
  const misplaced = useIsMember() && !isMemberPath(path)
  const navigate = useNavigate()
  useEffect(() => {
    if (misplaced) void navigate({ to: MEMBER_HOME, replace: true })
  }, [misplaced, navigate])
  const bare = shellless || gated
  const [prevBare, setPrevBare] = useState(bare)
  if (prevBare !== bare) {
    setPrevBare(bare)
    if (bare) setCmdOpen(false)
  }

  useEffect(() => {
    cmdOpenRef.current = !bare && cmdOpen
    if (bare) setCommandOverlayActive(false)
  }, [bare, cmdOpen])

  useEffect(() => {
    const key = navKeyOf(path)
    document.title = key ? t('app.title', { page: t(`nav.${key}`) }) : path.startsWith('/kit') ? t('app.title', { page: t('app.kit') }) : 'Godwit'
  }, [path, t])

  useEffect(() => {
    if (bare) return
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      const typing = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable)
      if ((e.key === 'k' || e.key === 'K') && (e.metaKey || e.ctrlKey)) {
        e.preventDefault()
        if (!cmdOpenRef.current) {
          prepareCommandOverlayOpen()
          setCmdOpen(true)
        } else {
          setCmdOpen(false)
        }
      } else if (e.key === '/' && !typing && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault()
        if (!cmdOpenRef.current) prepareCommandOverlayOpen()
        setCmdOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [bare])

  if (bare) {
    return (
      <div className="bare">
        <div className="bare__tools">
          <ThemeMenu />
          <LangMenu />
        </div>
        <main className="bare__main" id="main">
          {shellless ? <Outlet /> : <EmptyLine late>{t('data.loading')}</EmptyLine>}
        </main>
      </div>
    )
  }

  return (
    <div className="shell">
      <Rail path={path} onOpenSearch={() => setCmdOpen(true)} />
      <div className="shell__body">
        <main className="main" id="main">
          <SessionBanner />
          {misplaced || (capabilities === null && !path.startsWith('/kit')) ? (
            <div className="page">
              <EmptyLine framed late={!session.fault}>
                {session.fault ? t('data.failed') : t('data.loading')}
              </EmptyLine>
            </div>
          ) : (
            <Outlet />
          )}
          <EventSheetHost />
        </main>
      </div>
      <CommandMenu open={cmdOpen} onOpenChange={setCmdOpen} />
      <CodexLoginHost />
      <AccountPanels />
      <SlotOutlet name="drawers" props={undefined} />
    </div>
  )
}

function Rail({ path, onOpenSearch }: { path: string; onOpenSearch: () => void }) {
  const { t, i18n } = useTranslation()
  const ahead = useAhead()
  const compactShell = useCompactShell()
  const navSlots = useSlotItems('nav')
  const member = useIsMember()
  const canReadStatus = useHasPermission('gateway.read')
  const searchLabel = t(member ? 'command.memberPlaceholder' : 'header.search')
  const statusQuery = useStatus({ every: STATUS_POLL_MS, enabled: !member && canReadStatus })
  const needsPerson = statusQuery.data?.accounts.needs_person.length ?? 0
  const accountTotal = statusQuery.data?.accounts.total ?? null
  const active = navKeyOf(path)

  // The bar of a narrow screen shows a part of its entries: the one of the page is brought to its middle.
  const bar = useRef<HTMLElement>(null)
  useEffect(() => {
    const nav = bar.current
    const here = nav?.querySelector<HTMLElement>('[aria-current="page"]')
    if (compactShell && nav && here) nav.scrollLeft = here.offsetLeft - (nav.clientWidth - here.offsetWidth) / 2
  }, [compactShell, path])

  const renderLink = (item: NavSlotItem) => {
    const Icon = item.icon
    const on = active === item.id || item.match(path)
    const provided = navProvided(item.id as NavKey)
    const rightMeta: ReactNode =
      item.id === 'overview' && needsPerson > 0 ? (
        <Badge tone="red" className="rail__badge" aria-label={t('nav.accountsBadge', { n: fmtInt(needsPerson, i18n.language), count: needsPerson })}>
          {fmtInt(needsPerson, i18n.language)}
        </Badge>
      ) : item.id === 'accounts' && accountTotal !== null ? (
        <span className="rail__count tnum">{fmtInt(accountTotal, i18n.language)}</span>
      ) : null

    if (!provided) {
      return (
        <span key={item.id} className="rail__item" aria-disabled="true">
          <Icon size={16} strokeWidth={1.75} className="rail__icon" aria-hidden="true" />
          <span className="rail__text">{t(item.labelKey)}</span>
          {rightMeta}
        </span>
      )
    }

    const prefetchProps = item.prefetchKey && path !== item.to ? ahead(item.prefetchKey) : {}
    return (
      <Link
        key={item.id}
        to={item.to}
        activeOptions={{ exact: true }}
        className={on ? 'rail__item is-active' : 'rail__item'}
        aria-current={on ? 'page' : undefined}
        {...prefetchProps}
      >
        <Icon size={16} strokeWidth={1.75} className="rail__icon" aria-hidden="true" />
        <span className="rail__text">{t(item.labelKey)}</span>
        {rightMeta}
      </Link>
    )
  }

  const footerItems = navSlots.filter((item) => item.group === 'footer')

  return (
    <aside className="rail">
      <div className="rail__top">
        {pagesProvided.home ? (
          <Link to={member ? MEMBER_HOME : '/'} className="wordmark" aria-label="godwit">
            <Wordmark />
          </Link>
        ) : (
          <span className="wordmark" aria-disabled="true">
            <Wordmark />
          </span>
        )}
        {compactShell ? (
          <div className="rail__mobile-tools">
            <button
              type="button"
              className="rail__mobile-search"
              onClick={onOpenSearch}
              onKeyDown={ignoreRepeatEnter}
              aria-label={searchLabel}
            >
              <Search size={16} strokeWidth={2} aria-hidden="true" />
            </button>
            <IdentityMenu compact />
          </div>
        ) : null}
      </div>

      {compactShell ? null : (
        <div className="rail__search-wrap">
          <button
            type="button"
            className="search-trigger"
            onClick={onOpenSearch}
            onKeyDown={ignoreRepeatEnter}
            aria-label={searchLabel}
          >
            <Search size={14} strokeWidth={2} aria-hidden="true" />
            <span className="search-trigger__text">{t('header.quickJump')}</span>
            <Kbd>⌘K</Kbd>
          </button>
        </div>
      )}

      <nav ref={bar} className="rail__nav" aria-label={t('nav.label')}>
        {MAIN_GROUPS.map((groupId) => {
          const items = navSlots.filter((item) => item.group === groupId)
          if (items.length === 0) return null
          return (
            <div key={groupId} className="rail__group">
              <div className="rail__group-label">{t(`nav.group.${groupId}`)}</div>
              <div className="rail__list">{items.map(renderLink)}</div>
            </div>
          )
        })}
        {footerItems.length > 0 ? <div className="rail__footer-nav">{footerItems.map(renderLink)}</div> : null}
      </nav>

      <div className="rail__foot">
        <IdentityMenu />
        <SignOutButton />
      </div>
    </aside>
  )
}

function IdentityMenu({ compact = false }: { compact?: boolean }) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const theme = useTheme()
  const { signingOut } = useSession()
  const actor = useCapabilityState()?.actor ?? null
  const role = actor ? t(`header.role.${actor.role}`) : null
  const label = actor ? t('header.accountMenuOf', { name: actor.username, role }) : t('header.accountMenu')
  const Avatar = actor?.role === 'member' ? UserRound : ShieldCheck
  const canReadSettings = useHasPermission('gateway.read') && actor?.role !== 'member'
  const canChangePassword = useHasPermission('auth.change_own_password')
  const canManageTokens = useHasPermission('auth.manage_own_tokens')
  return (
    <Menu>
      <MenuTrigger asChild>
        {compact ? (
          <Button variant="ghost" size="sm" icon aria-label={label}>
            <Avatar size={16} strokeWidth={1.75} aria-hidden="true" />
          </Button>
        ) : (
          <button type="button" className="rail__identity" aria-label={label}>
            <span className="rail__avatar" aria-hidden="true">
              <Avatar size={14} strokeWidth={2} />
            </span>
            <span className="rail__identity-text">{actor ? actor.username : t('header.singleAdmin')}</span>
            {role ? <span className="rail__identity-role">{role}</span> : null}
            <ChevronUp size={14} strokeWidth={1.75} className="rail__identity-chev" aria-hidden="true" />
          </button>
        )}
      </MenuTrigger>
      <MenuContent align={compact ? 'end' : 'start'} side={compact ? 'bottom' : 'top'} yieldFocus={() => accountStore.get() !== null}>
        {compact && actor ? (
          <MenuLabel>
            {actor.username} · {role}
          </MenuLabel>
        ) : null}
        {compact && canReadSettings ? (
          <>
            <MenuItem onSelect={() => void navigate({ to: '/settings', search: {} })}>
              <Settings size={14} strokeWidth={2} aria-hidden="true" />
              {t('nav.settings')}
            </MenuItem>
            <MenuSeparator />
          </>
        ) : null}
        {canChangePassword ? (
          <MenuItem onSelect={() => openAccountPanel('password')}>
            <LockKeyhole size={14} strokeWidth={2} aria-hidden="true" />
            {t('header.changePassword')}
          </MenuItem>
        ) : null}
        {canManageTokens ? (
          <MenuItem onSelect={() => openAccountPanel('tokens')}>
            <KeyRound size={14} strokeWidth={2} aria-hidden="true" />
            {t('header.apiTokens')}
          </MenuItem>
        ) : null}
        {canChangePassword || canManageTokens ? <MenuSeparator /> : null}
        <MenuLabel>{t('header.theme')}</MenuLabel>
        <MenuRadioGroup<ThemeChoice> value={theme} onChange={setTheme}>
          <MenuRadioItem value="system">{t('header.themeSystem')}</MenuRadioItem>
          <MenuRadioItem value="light">{t('header.themeLight')}</MenuRadioItem>
          <MenuRadioItem value="dark">{t('header.themeDark')}</MenuRadioItem>
        </MenuRadioGroup>
        <MenuSeparator />
        <MenuLabel>{t('header.language')}</MenuLabel>
        <MenuRadioGroup<Lang> value={i18n.language as Lang} onChange={setLang}>
          <MenuRadioItem value="zh-CN">简体中文</MenuRadioItem>
          <MenuRadioItem value="en">English</MenuRadioItem>
        </MenuRadioGroup>
        <MenuSeparator />
        <MenuItem danger disabled={signingOut} onSelect={() => void signOut()}>
          <LogOut size={14} strokeWidth={2} aria-hidden="true" />
          {t('header.signOut')}
        </MenuItem>
      </MenuContent>
    </Menu>
  )
}

function SignOutButton() {
  const { t } = useTranslation()
  const { signingOut } = useSession()
  return (
    <Tooltip content={t('header.signOut')}>
      <Button variant="ghost" size="xs" icon aria-label={t('header.signOut')} disabled={signingOut} onClick={() => void signOut()}>
        <LogOut size={15} strokeWidth={1.75} aria-hidden="true" />
      </Button>
    </Tooltip>
  )
}

function ThemeMenu() {
  const { t } = useTranslation()
  const theme = useTheme()
  const Icon = theme === 'dark' ? Moon : theme === 'light' ? Sun : Monitor
  return (
    <Menu>
      <Tooltip content={t('header.theme')}>
        <MenuTrigger asChild>
          <Button variant="ghost" size="sm" icon aria-label={t('header.theme')}>
            <Icon size={16} strokeWidth={2} aria-hidden="true" />
          </Button>
        </MenuTrigger>
      </Tooltip>
      <MenuContent align="end">
        <MenuLabel>{t('header.theme')}</MenuLabel>
        <MenuRadioGroup<ThemeChoice> value={theme} onChange={setTheme}>
          <MenuRadioItem value="system">{t('header.themeSystem')}</MenuRadioItem>
          <MenuRadioItem value="light">{t('header.themeLight')}</MenuRadioItem>
          <MenuRadioItem value="dark">{t('header.themeDark')}</MenuRadioItem>
        </MenuRadioGroup>
      </MenuContent>
    </Menu>
  )
}

function LangMenu() {
  const { t, i18n } = useTranslation()
  return (
    <Menu>
      <Tooltip content={t('header.language')}>
        <MenuTrigger asChild>
          <Button variant="ghost" size="sm" icon aria-label={t('header.language')}>
            <Languages size={16} strokeWidth={2} aria-hidden="true" />
          </Button>
        </MenuTrigger>
      </Tooltip>
      <MenuContent align="end">
        <MenuLabel>{t('header.language')}</MenuLabel>
        <MenuRadioGroup<Lang> value={i18n.language as Lang} onChange={setLang}>
          <MenuRadioItem value="zh-CN">简体中文</MenuRadioItem>
          <MenuRadioItem value="en">English</MenuRadioItem>
        </MenuRadioGroup>
      </MenuContent>
    </Menu>
  )
}

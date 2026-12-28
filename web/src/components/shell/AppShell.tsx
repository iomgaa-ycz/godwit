import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router'
import { ChevronUp, Languages, LogOut, Monitor, Moon, Search, Settings, ShieldCheck, Sun } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { isSignInPath } from '../../app/session'
import { setTheme, useTheme, type ThemeChoice } from '../../app/theme'
import { setLang, type Lang } from '../../i18n'
import { fmtInt } from '../../lib/format'
import { pagesProvided, signOut, useSession, useStatus } from '../../data'
import { useCompactShell } from '../../lib/narrow'
import { registerConsoleModules } from '../../modules/register'
import { ConsoleRuntimeProvider, SlotOutlet, useCapabilityState, useHasPermission, useOptionalRuntime, useSlotItems, type NavGroupId, type NavSlotItem } from '../../runtime'
import { EmptyLine } from '../blocks/EmptyLine'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import { Kbd } from '../ui/kbd'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuRadioGroup, MenuRadioItem, MenuSeparator, MenuTrigger } from '../ui/menu'
import { ignoreRepeatEnter, prepareCommandOverlayOpen, setCommandOverlayActive } from '../ui/overlay'
import { Tooltip } from '../ui/tooltip'
import { CodexLoginHost } from '../data/AccountAction'
import { EventSheetHost } from '../events/EventSheet'
import { useAhead } from './ahead'
import { CommandMenu } from './CommandMenu'
import { navKeyOf, navProvided, type NavKey } from './nav'
import { SessionBanner } from './SessionBanner'
import { Wordmark } from './Wordmark'

const STATUS_POLL_MS = 15_000

const MAIN_GROUPS: readonly NavGroupId[] = ['runtime', 'supply', 'usage']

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
  const signIn = isSignInPath(path)
  const [prevSignIn, setPrevSignIn] = useState(signIn)
  if (prevSignIn !== signIn) {
    setPrevSignIn(signIn)
    if (signIn) setCmdOpen(false)
  }
  const session = useSession()
  const capabilities = useCapabilityState()

  useEffect(() => {
    cmdOpenRef.current = !signIn && cmdOpen
    if (signIn) setCommandOverlayActive(false)
  }, [signIn, cmdOpen])

  useEffect(() => {
    const key = navKeyOf(path)
    document.title = key ? t('app.title', { page: t(`nav.${key}`) }) : path.startsWith('/kit') ? t('app.title', { page: t('app.kit') }) : 'Godwit'
  }, [path, t])

  useEffect(() => {
    if (signIn) return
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
  }, [signIn])

  if (signIn) {
    return (
      <div className="bare">
        <div className="bare__tools">
          <ThemeMenu />
          <LangMenu />
        </div>
        <main className="bare__main" id="main">
          <Outlet />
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
          {capabilities === null && !path.startsWith('/kit') ? (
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
      <SlotOutlet name="drawers" props={undefined} />
    </div>
  )
}

function Rail({ path, onOpenSearch }: { path: string; onOpenSearch: () => void }) {
  const { t, i18n } = useTranslation()
  const ahead = useAhead()
  const compactShell = useCompactShell()
  const navSlots = useSlotItems('nav')
  const statusQuery = useStatus({ every: STATUS_POLL_MS })
  const needsPerson = statusQuery.data?.accounts.needs_person.length ?? 0
  const accountTotal = statusQuery.data?.accounts.total ?? null
  const active = navKeyOf(path)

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
          <Link to="/" className="wordmark" aria-label="godwit">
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
              aria-label={t('header.search')}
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
            aria-label={t('header.search')}
          >
            <Search size={14} strokeWidth={2} aria-hidden="true" />
            <span className="search-trigger__text">{t('header.quickJump')}</span>
            <Kbd>⌘K</Kbd>
          </button>
        </div>
      )}

      <nav className="rail__nav" aria-label={t('nav.label')}>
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
  const canReadSettings = useHasPermission('gateway.read')
  return (
    <Menu>
      <MenuTrigger asChild>
        {compact ? (
          <Button variant="ghost" size="sm" icon aria-label={t('header.accountMenu')}>
            <ShieldCheck size={16} strokeWidth={1.75} aria-hidden="true" />
          </Button>
        ) : (
          <button type="button" className="rail__identity" aria-label={t('header.accountMenu')}>
            <span className="rail__avatar" aria-hidden="true">
              <ShieldCheck size={14} strokeWidth={2} />
            </span>
            <span className="rail__identity-text">{t('header.singleAdmin')}</span>
            <ChevronUp size={14} strokeWidth={1.75} className="rail__identity-chev" aria-hidden="true" />
          </button>
        )}
      </MenuTrigger>
      <MenuContent align={compact ? 'end' : 'start'} side={compact ? 'bottom' : 'top'}>
        {compact && canReadSettings ? (
          <>
            <MenuItem onSelect={() => void navigate({ to: '/settings', search: {} })}>
              <Settings size={14} strokeWidth={2} aria-hidden="true" />
              {t('nav.settings')}
            </MenuItem>
            <MenuSeparator />
          </>
        ) : null}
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

import { Link, Outlet, useRouterState } from '@tanstack/react-router'
import { Languages, LogOut, Monitor, Moon, Search, Sun } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { isSignInPath } from '../../app/session'
import { setTheme, useTheme, type ThemeChoice } from '../../app/theme'
import { setLang, type Lang } from '../../i18n'
import { fmtInt } from '../../lib/format'
import { pagesProvided, signOut, useSession, useStatus } from '../../data'
import { Badge } from '../ui/badge'
import { Button } from '../ui/button'
import { Kbd } from '../ui/kbd'
import { Menu, MenuContent, MenuLabel, MenuRadioGroup, MenuRadioItem, MenuTrigger } from '../ui/menu'
import { Tooltip } from '../ui/tooltip'
import { CodexLoginHost } from '../data/AccountAction'
import { EventSheetHost } from '../events/EventSheet'
import { useAhead } from './ahead'
import { CommandMenu } from './CommandMenu'
import { NAV, navKeyOf, navProvided } from './nav'
import { SessionBanner } from './SessionBanner'
import { Wordmark } from './Wordmark'

/** The status read that feeds the red count, in ms. */
const STATUS_POLL_MS = 15_000

export function AppShell() {
  const [cmdOpen, setCmdOpen] = useState(false)
  const { t } = useTranslation()
  const path = useRouterState({ select: (s) => s.location.pathname })

  // Tab title: "{page} · godwit".
  useEffect(() => {
    const key = navKeyOf(path)
    document.title = key ? t('app.title', { page: t(`nav.${key}`) }) : path.startsWith('/kit') ? t('app.title', { page: t('app.kit') }) : 'godwit'
  }, [path, t])

  // ⌘K / Ctrl+K toggles search; "/" opens it when not typing.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      const typing = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable)
      if ((e.key === 'k' || e.key === 'K') && (e.metaKey || e.ctrlKey)) {
        e.preventDefault()
        setCmdOpen((o) => !o)
      } else if (e.key === '/' && !typing && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault()
        setCmdOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  if (isSignInPath(path)) {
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
      <header className="topbar">
        <div className="topbar__inner">
          {pagesProvided.home ? (
            <Link to="/" className="wordmark" aria-label="godwit">
              <Wordmark />
            </Link>
          ) : (
            <span className="wordmark" aria-disabled="true">
              <Wordmark />
            </span>
          )}
          <div className="topbar__tools">
            <button type="button" className="search-trigger" onClick={() => setCmdOpen(true)} aria-label={t('header.search')}>
              <Search size={16} strokeWidth={2} aria-hidden="true" />
              <span className="search-trigger__text">{t('header.search')}</span>
              <Kbd>⌘K</Kbd>
            </button>
            <ThemeMenu />
            <LangMenu />
            <SignOutButton />
          </div>
        </div>
      </header>
      <TabNav path={path} />
      <main className="main" id="main">
        <SessionBanner />
        <Outlet />
        <EventSheetHost />
      </main>
      <CommandMenu open={cmdOpen} onOpenChange={setCmdOpen} />
      <CodexLoginHost />
    </div>
  )
}

/** 项目 · 调用 · 账号 · 设置. Only 账号 ever carries a number: accounts that need a person (red). An item somebody rests on reads its page's figures ahead of the press; the page on screen reads its own. */
function TabNav({ path }: { path: string }) {
  const { t, i18n } = useTranslation()
  const ahead = useAhead()
  const needsPerson = useStatus({ every: STATUS_POLL_MS }).data?.accounts.needs_person.length ?? 0
  const active = navKeyOf(path)
  return (
    <nav className="tabs" aria-label={t('nav.label')}>
      <div className="tabs__inner">
        <div className="tabs__list">
          {NAV.map((n) => {
            const on = active === n.key
            const badge = n.key === 'accounts' ? needsPerson : 0
            if (!navProvided(n.key)) {
              return (
                <span key={n.key} className="tabs__item" aria-disabled="true">
                  {t(`nav.${n.key}`)}
                </span>
              )
            }
            // The router marks a link by its path alone; exact keeps it from lighting /calls on a page that belongs to another item.
            return (
              <Link key={n.key} to={n.to} activeOptions={{ exact: true }} className={on ? 'tabs__item is-active' : 'tabs__item'} aria-current={on ? 'page' : undefined} {...(path === n.to ? {} : ahead(n.key))}>
                {t(`nav.${n.key}`)}
                {badge > 0 ? (
                  <Badge tone="red" aria-label={t('nav.accountsBadge', { n: fmtInt(badge, i18n.language), count: badge })}>
                    {fmtInt(badge, i18n.language)}
                  </Badge>
                ) : null}
              </Link>
            )
          })}
        </div>
      </div>
    </nav>
  )
}

function SignOutButton() {
  const { t } = useTranslation()
  const { signingOut } = useSession()
  return (
    <Tooltip content={t('header.signOut')}>
      <Button variant="ghost" size="sm" icon aria-label={t('header.signOut')} disabled={signingOut} onClick={() => void signOut()}>
        <LogOut size={16} strokeWidth={2} aria-hidden="true" />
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
      <MenuContent>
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
      <MenuContent>
        <MenuLabel>{t('header.language')}</MenuLabel>
        <MenuRadioGroup<Lang> value={i18n.language as Lang} onChange={setLang}>
          <MenuRadioItem value="zh-CN">简体中文</MenuRadioItem>
          <MenuRadioItem value="en">English</MenuRadioItem>
        </MenuRadioGroup>
      </MenuContent>
    </Menu>
  )
}

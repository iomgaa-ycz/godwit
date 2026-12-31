import { createRootRoute, createRoute, createRouter, lazyRouteComponent, redirect } from '@tanstack/react-router'
import { checkEntry } from './session'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { AppShell } from '../components/shell/AppShell'
import { AppLinkTo } from '../components/ui/app-link'
import { Button, buttonClass } from '../components/ui/button'
import { EmptyLine } from '../components/blocks/EmptyLine'
import { myHomeLink, plainLink, type SettingsSection, type TeamTab } from '../lib/links'
import { parseSearchString, stringifySearchRecord } from '../lib/search'
import type { AccountBucket } from '../data'
import type { PluginSlotName } from '../data/contract'
import { BUDGETS_GATE, KEYS_GATE, MY_KEYS_GATE, MY_PROJECTS_GATE, TEAM_GATE, useGate, useHasFeature, useIsMember, type CapabilityGate } from '../runtime'
import AccountsPage from '../pages/accounts'
import AccountDetailPage from '../pages/accounts/detail'
import BudgetsPage from '../pages/budgets'
import CallsPage from '../pages/calls'
import CallDetailPage from '../pages/calls/detail'
import HomePage from '../pages/home'
import KeysPage from '../pages/keys'
import MyHomePage from '../pages/my'
import MyCallDetailPage from '../pages/my/callDetail'
import MyCallsPage from '../pages/my/calls'
import MyKeysPage from '../pages/my/keys'
import MyProjectPage from '../pages/my/project'
import MyProjectsPage from '../pages/my/projects'
import ProjectsPage from '../pages/projects'
import ProjectPage from '../pages/project'
import RefusedPage from '../pages/refused'
import SettingsPage from '../pages/settings'
import SignInPage from '../pages/sign-in'
import BootstrapPage from '../pages/sign-in/bootstrap'
import ChangePasswordPage from '../pages/sign-in/change-password'
import TeamPage from '../pages/team'

const AccountEditPage = lazyRouteComponent(() => import('../pages/accounts/edit'))
const AccountNewPage = lazyRouteComponent(() => import('../pages/accounts/new'))
const KitPage = lazyRouteComponent(() => import('../pages/kit'))

const text = (v: unknown): string | undefined => (typeof v === 'string' && v ? v : typeof v === 'number' && Number.isFinite(v) ? String(v) : undefined)
const oneOf = <T extends string>(v: unknown, values: readonly T[]): T | undefined => ((values as readonly unknown[]).includes(v) ? (v as T) : undefined)

type Value = string | number | boolean
export type AddressSearch = Record<string, Value>

const keep =
  (keys: readonly string[]) =>
  (s: Record<string, unknown>): AddressSearch => {
    const out: AddressSearch = {}
    for (const k of keys) {
      const v = s[k]
      if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') out[k] = v
    }
    return out
  }

const SLOTS = ['ingress', 'kind', 'auth', 'transform', 'cache', 'meter', 'strategy', 'upstream', 'translator', 'policy', 'observer', 'sink', 'store', 'api'] as const satisfies readonly PluginSlotName[]

const WINDOW = ['period', 'from', 'to', 'range'] as const
const CALLS_KEYS = [
  ...WINDOW, 'result', 'outcome', 'reason', 'stop', 'code', 'code_missing', 'category', 'mark', 'admission', 'skip_reason', 'account', 'adapter', 'model', 'candidate_model', 'project', 'declared_project', 'key_id', 'policy', 'policy_source',
  'deadline_source', 'call_kind', 'protocol', 'ingress', 'session', 'call_id', 'status', 'upstream_status', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'phase', 'sort_by', 'order', 'page', 'group',
  'key', 'mode', 'declared', 'noProject', 'end', 'state', 'sort', 'event', 'event_impact', 'pricing_status', 'cost_missing', 'list_unpriced',
] as const

const callsSearch = (s: Record<string, unknown>): AddressSearch => {
  const ev = text(s.ev)
  return { ...keep(CALLS_KEYS)(s), ...(ev ? { ev } : {}) }
}

export type CallTab = 'timeline' | 'received' | 'raw'
export interface CallDetailSearch {
  tab?: CallTab
  process?: string
  ev?: string
}

export interface AccountsSearch {
  bucket?: AccountBucket
  ev?: string
}

export interface AccountNewSearch {
  preset?: string
}

export type AccountTab = 'overview' | 'failures' | 'config'
export interface AccountDetailSearch {
  tab?: AccountTab
  ev?: string
}

export type AccountEditSearch = Record<string, never>

export interface SettingsSearch {
  section?: SettingsSection
  slot?: PluginSlotName
}

export interface TeamSearch {
  tab?: TeamTab
  group?: string
  user?: string
  project?: string
}

export interface MyKeysSearch {
  key?: string
  include_archived?: boolean
}
export interface KeysSearch extends MyKeysSearch {
  owner?: string
}

export type MyCallTab = 'received' | 'raw'
export interface MyCallDetailSearch {
  tab?: MyCallTab
  process?: string
}

export interface SignInSearch {
  next?: string
}

function NotFound() {
  const { t } = useTranslation()
  const member = useIsMember()
  return (
    <div className="page">
      <EmptyLine
        framed
        action={
          <AppLinkTo link={member ? myHomeLink() : plainLink('/')} className={buttonClass('secondary', 'sm')}>
            {t(member ? 'routeNotFound.backToMine' : 'routeNotFound.back')}
          </AppLinkTo>
        }
      >
        {t('routeNotFound.title')}
      </EmptyLine>
    </div>
  )
}

const FEATURE_OFF = { team: 'gate.teamOff', budgets: 'gate.budgetsOff' } as const

function gated(gate: Omit<CapabilityGate, 'feature'> & { feature?: keyof typeof FEATURE_OFF }, Page: () => ReactNode): () => ReactNode {
  const { feature } = gate
  return function GatedPage() {
    const { t } = useTranslation()
    const open = useGate(gate)
    const isOn = useHasFeature(feature ?? 'team')
    if (open) return <Page />
    return (
      <div className="page">
        <EmptyLine framed>{t(feature && !isOn ? FEATURE_OFF[feature] : 'gate.forbidden')}</EmptyLine>
      </div>
    )
  }
}

function PageFailed() {
  const { t } = useTranslation()
  return (
    <div className="page">
      <EmptyLine
        framed
        action={
          <Button variant="secondary" size="sm" onClick={() => window.location.reload()}>
            {t('routeFailed.again')}
          </Button>
        }
      >
        {t('routeFailed.title')}
      </EmptyLine>
    </div>
  )
}

async function requireSession({ location }: { location: { pathname: string; href: string } }): Promise<void> {
  const target = await checkEntry(location)
  if (target !== null) throw redirect(target as never)
}

const rootRoute = createRootRoute({ component: AppShell, notFoundComponent: NotFound, beforeLoad: requireSession })

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  validateSearch: keep(WINDOW),
  component: HomePage,
})

const projectsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'projects',
  validateSearch: keep(WINDOW),
  component: ProjectsPage,
})

const projectSearch = keep([...WINDOW, 'tab', 'result', 'page', 'name'])

const toCalls = (search: AddressSearch, list: '/calls' | '/my/calls' = '/calls') => replaceWith(list, { project: 'none', period: search.period, from: search.from, to: search.to, range: search.range })

function replaceWith(to: string, search: Record<string, unknown>) {
  return { to, search, replace: true } as unknown as Parameters<typeof redirect>[0]
}

const projectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'projects/$name',
  validateSearch: projectSearch,
  beforeLoad: ({ params, search }) => {
    if (params.name === 'none') throw redirect(toCalls(search))
  },
  component: ProjectPage,
})

const projectByNameRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'projects/by-name',
  validateSearch: projectSearch,
  beforeLoad: ({ search }) => {
    if (search.name === 'none') throw redirect(toCalls(search))
  },
  component: ProjectPage,
})

const refusedRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'calls/refused',
  validateSearch: keep([...WINDOW, 'page']),
  component: RefusedPage,
})

const callsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'calls',
  validateSearch: callsSearch,
  component: CallsPage,
})

const callDetailRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'calls/$id',
  validateSearch: (s: Record<string, unknown>): CallDetailSearch => ({ tab: oneOf(s.tab, ['received', 'raw'] as const), ...(typeof s.process === 'string' ? { process: s.process } : {}), ev: text(s.ev) }),
  component: CallDetailPage,
})

const accountsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'accounts',
  validateSearch: (s: Record<string, unknown>): AccountsSearch => ({ bucket: oneOf(s.bucket, ['normal', 'resting', 'attention'] as const), ev: text(s.ev) }),
  component: AccountsPage,
})

const accountNewRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'accounts/new',
  validateSearch: (s: Record<string, unknown>): AccountNewSearch => ({ preset: text(s.preset) }),
  component: AccountNewPage,
})

const accountDetailRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'accounts/$id',
  validateSearch: (s: Record<string, unknown>): AccountDetailSearch => ({ tab: oneOf(s.tab, ['failures', 'config', 'attempts', 'requests'] as const) as AccountDetailSearch['tab'], ev: text(s.ev) }),
  beforeLoad: ({ search, params }) => {
    const tab = search.tab as string | undefined
    if (tab === 'attempts' || tab === 'requests') throw redirect({ to: '/calls', search: { account: params.id }, replace: true })
  },
  component: AccountDetailPage,
})

const accountDetailAliasRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'accounts/$id/detail',
  validateSearch: (s: Record<string, unknown>): AccountDetailSearch => ({ tab: oneOf(s.tab, ['failures', 'config'] as const), ev: text(s.ev) }),
  component: AccountDetailPage,
})

const accountEditRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'accounts/$id/edit',
  validateSearch: (): AccountEditSearch => ({}),
  component: AccountEditPage,
})

const OLD_SECTIONS: Record<string, SettingsSection> = { runtime: 'gateway', proxy: 'gateway', console: 'gateway', reload: 'gateway', gateway: 'gateway', keys: 'keys', failure: 'policies', modes: 'policies', policies: 'policies', plugins: 'plugins', pricing: 'pricing' }

const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'settings',
  validateSearch: (s: Record<string, unknown>): SettingsSearch => ({
    section: (oneOf(s.section, ['presets'] as const) ?? (typeof s.section === 'string' && Object.prototype.hasOwnProperty.call(OLD_SECTIONS, s.section) ? OLD_SECTIONS[s.section] : undefined)) as SettingsSection | undefined,
    slot: s.slot === 'translate' ? 'translator' : oneOf(s.slot, SLOTS),
  }),
  beforeLoad: ({ search }) => {
    if ((search.section as string | undefined) === 'presets') throw redirect({ to: '/accounts/new', replace: true })
  },
  component: SettingsPage,
})

const teamRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'team',
  validateSearch: (s: Record<string, unknown>): TeamSearch => ({ tab: oneOf(s.tab, ['groups', 'members', 'projects'] as const), group: text(s.group), user: text(s.user), project: text(s.project) }),
  component: gated(TEAM_GATE, TeamPage),
})

const myKeysSearch = (s: Record<string, unknown>): MyKeysSearch => ({ key: text(s.key), include_archived: s.include_archived === true || s.include_archived === 'true' || undefined })

const keysRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'keys',
  validateSearch: (s: Record<string, unknown>): KeysSearch => ({ ...myKeysSearch(s), owner: text(s.owner) }),
  component: gated(KEYS_GATE, KeysPage),
})

const budgetsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'budgets',
  validateSearch: keep(['rule', 'scope', 'project', 'user', 'key', 'metric', 'state', 'managed_by']),
  component: gated(BUDGETS_GATE, BudgetsPage),
})

const MY_WINDOW = ['period', 'from', 'to'] as const

const myHomeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my',
  validateSearch: keep(MY_WINDOW),
  component: MyHomePage,
})

const myKeysRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/keys',
  validateSearch: myKeysSearch,
  component: gated(MY_KEYS_GATE, MyKeysPage),
})

const myProjectsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/projects',
  validateSearch: keep(MY_WINDOW),
  component: gated(MY_PROJECTS_GATE, MyProjectsPage),
})

const myProjectSearch = keep([...MY_WINDOW, 'tab', 'result', 'page', 'name'])

const myProjectRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/projects/$name',
  validateSearch: myProjectSearch,
  beforeLoad: ({ params, search }) => {
    if (params.name === 'none') throw redirect(toCalls(search, '/my/calls'))
  },
  component: gated(MY_PROJECTS_GATE, MyProjectPage),
})

const myProjectByNameRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/projects/by-name',
  validateSearch: myProjectSearch,
  beforeLoad: ({ search }) => {
    if (search.name === 'none') throw redirect(toCalls(search, '/my/calls'))
  },
  component: gated(MY_PROJECTS_GATE, MyProjectPage),
})

const MY_CALLS_ADDRESS = [
  ...MY_WINDOW, 'result', 'outcome', 'reason', 'stop', 'code', 'code_missing', 'category', 'mark', 'admission', 'model', 'candidate_model', 'project', 'declared_project', 'key_id', 'policy', 'policy_source',
  'deadline_source', 'call_kind', 'protocol', 'ingress', 'session', 'call_id', 'status', 'upstream_status', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'phase', 'sort_by', 'order', 'page', 'group', 'cost_missing', 'list_unpriced',
] as const

const myCallsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/calls',
  validateSearch: keep(MY_CALLS_ADDRESS),
  component: gated({ permission: 'calls.read_own' }, MyCallsPage),
})

const myCallDetailRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/calls/$id',
  validateSearch: (s: Record<string, unknown>): MyCallDetailSearch => ({ tab: oneOf(s.tab, ['received', 'raw'] as const), ...(typeof s.process === 'string' ? { process: s.process } : {}) }),
  component: gated({ permission: 'calls.read_own' }, MyCallDetailPage),
})

const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'sign-in',
  validateSearch: (s: Record<string, unknown>): SignInSearch => ({ next: text(s.next) }),
  component: SignInPage,
})

const bootstrapRoute = createRoute({ getParentRoute: () => rootRoute, path: 'bootstrap', component: BootstrapPage })

const changePasswordRoute = createRoute({ getParentRoute: () => rootRoute, path: 'change-password', component: ChangePasswordPage })

const kitRoute = createRoute({ getParentRoute: () => rootRoute, path: 'kit', component: KitPage })

const routeTree = rootRoute.addChildren([
  homeRoute,
  projectsRoute,
  projectRoute,
  projectByNameRoute,
  callsRoute,
  refusedRoute,
  callDetailRoute,
  accountsRoute,
  accountNewRoute,
  accountDetailRoute,
  accountDetailAliasRoute,
  accountEditRoute,
  settingsRoute,
  teamRoute,
  keysRoute,
  budgetsRoute,
  myHomeRoute,
  myKeysRoute,
  myProjectsRoute,
  myProjectRoute,
  myProjectByNameRoute,
  myCallsRoute,
  myCallDetailRoute,
  signInRoute,
  bootstrapRoute,
  changePasswordRoute,
  kitRoute,
])

export const router = createRouter({ routeTree, basepath: '/admin', defaultPreload: false, defaultErrorComponent: PageFailed, scrollRestoration: true, search: { strict: true }, parseSearch: parseSearchString, stringifySearch: stringifySearchRecord })

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

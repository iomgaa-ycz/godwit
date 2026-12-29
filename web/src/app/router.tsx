// Routes. Pages are default exports in src/pages/<key>/; search params are
// validated here once and pages read them with useSearch({ from: '<path>' }),
// params with useParams({ from: '<path>' }). Page packages never edit this
// file: a page that needs a new param adds it here in the same change.

import { createRootRoute, createRoute, createRouter, lazyRouteComponent, redirect } from '@tanstack/react-router'
import { checkEntry } from './session'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { AppShell } from '../components/shell/AppShell'
import { AppLinkTo } from '../components/ui/app-link'
import { Button, buttonClass } from '../components/ui/button'
import { EmptyLine } from '../components/blocks/EmptyLine'
import { myHomeLink, plainLink, type TeamTab } from '../lib/links'
import { parseSearchString, stringifySearchRecord } from '../lib/search'
import type { AccountBucket } from '../data'
import type { PluginSlotName } from '../data/contract'
import { KEYS_GATE, MY_KEYS_GATE, MY_PROJECTS_GATE, TEAM_GATE, useGate, useHasFeature, useIsMember, type CapabilityGate } from '../runtime'
import AccountsPage from '../pages/accounts'
import AccountDetailPage from '../pages/accounts/detail'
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

// Every page that is read comes with the console: a file of its own would save
// a visit a few kilobytes and cost the page one more round trip. The account
// forms and the component gallery are files of their own, read on the way to
// them; the router waits for the file, so the page before it stays until the
// new one can be drawn.
const AccountEditPage = lazyRouteComponent(() => import('../pages/accounts/edit'))
const AccountNewPage = lazyRouteComponent(() => import('../pages/accounts/new'))
const KitPage = lazyRouteComponent(() => import('../pages/kit'))

// ---------------------------------------------------------------------------
// Parsers. The search parser (src/lib/search.ts) hands over the decoded text
// of every key, so a name that looks like a number stays text; validators
// below pick the keys a route knows and give each back as written, old words
// included. Turning old words into the contract's happens after a page
// mounts (data/views/calls.ts), never while the address is being committed.

const text = (v: unknown): string | undefined => (typeof v === 'string' && v ? v : typeof v === 'number' && Number.isFinite(v) ? String(v) : undefined)
const oneOf = <T extends string>(v: unknown, values: readonly T[]): T | undefined => ((values as readonly unknown[]).includes(v) ? (v as T) : undefined)

type Value = string | number | boolean
export type AddressSearch = Record<string, Value>

/** The keys of `keys` present in the address, with their values as written. */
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
/** Every key the calls page reads: the contract's words, the old ones, and the page's own state. */
const CALLS_KEYS = [
  ...WINDOW, 'result', 'outcome', 'reason', 'stop', 'code', 'code_missing', 'category', 'mark', 'admission', 'skip_reason', 'account', 'adapter', 'model', 'candidate_model', 'project', 'declared_project', 'key_id', 'policy', 'policy_source',
  'deadline_source', 'call_kind', 'protocol', 'ingress', 'session', 'call_id', 'status', 'upstream_status', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'phase', 'sort_by', 'order', 'page', 'group',
  'key', 'mode', 'declared', 'noProject', 'end', 'state', 'sort', 'event', 'event_impact',
] as const

/** The calls page's keys as written, and the event panel's `ev` read as on every other page: an empty one is no panel. */
const callsSearch = (s: Record<string, unknown>): AddressSearch => {
  const ev = text(s.ev)
  return { ...keep(CALLS_KEYS)(s), ...(ev ? { ev } : {}) }
}

export type CallTab = 'timeline' | 'received' | 'raw'
/** A call's identity is `id` in the path and `process` here; `process` is read by whether the key is there, not by its value. */
export interface CallDetailSearch {
  tab?: CallTab
  process?: string
  ev?: string
}

/** `/accounts`: the status counts filter the table. */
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

export type SettingsSection = 'policies' | 'keys' | 'plugins' | 'gateway'
/** `/settings?section=`; `slot` opens that plugin slot's drawer. */
export interface SettingsSearch {
  section?: SettingsSection
  slot?: PluginSlotName
}

/** `/team`: the open tab, and the group, user or project it opens with. */
export interface TeamSearch {
  tab?: TeamTab
  group?: string
  user?: string
  project?: string
}

/** `/my/keys`, and `/keys` with the owner beside it: the chosen key, and whether archived ones are listed. */
export interface MyKeysSearch {
  key?: string
  include_archived?: boolean
}
export interface KeysSearch extends MyKeysSearch {
  owner?: string
}

export type MyCallTab = 'received' | 'raw'
/** One of the user's own calls: its identity is told as on `/calls/$id`. */
export interface MyCallDetailSearch {
  tab?: MyCallTab
  process?: string
}

export interface SignInSearch {
  next?: string
}

// ---------------------------------------------------------------------------
// Routes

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

/** A page behind a gate: without what it asks for the page is not drawn at all, so nothing it would read is asked for, and one line says why. */
function gated(gate: CapabilityGate, Page: () => ReactNode): () => ReactNode {
  return function GatedPage() {
    const { t } = useTranslation()
    const open = useGate(gate)
    const team = useHasFeature('team')
    if (open) return <Page />
    return (
      <div className="page">
        <EmptyLine framed>{t(gate.feature === 'team' && !team ? 'gate.teamOff' : 'gate.forbidden')}</EmptyLine>
      </div>
    )
  }
}

/** A page whose file could not be read, or that broke while it was drawn: a load of the whole console recovers either. */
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

/**
 * Every page but the sign-in page waits for the session check. A missing
 * session, a gateway not set up yet and a password that has to change redirect
 * once; a load that lost the race to another such navigation ends without a
 * second history entry or a page.
 */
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

/** Calls that named no project are not a project: they live in the calls list, over the same window. */
const toCalls = (search: AddressSearch, list: '/calls' | '/my/calls' = '/calls') => replaceWith(list, { project: 'none', period: search.period, from: search.from, to: search.to, range: search.range })

/** The one place a route's own redirect target is asserted: the target is built from the address as it came, whose keys no route type lists. */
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

/** The one static path for every name that is not a safe path segment; the name is in the query. Static, so it wins over `$name`. */
const projectByNameRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'projects/by-name',
  validateSearch: projectSearch,
  beforeLoad: ({ search }) => {
    if (search.name === 'none') throw redirect(toCalls(search))
  },
  component: ProjectPage,
})

/** 被拒的调用: the four counts, the blocks by key and by declared project, and the rows. Static, so it wins over `calls/$id`. */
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
  // Old tabs pass validation only so beforeLoad can redirect them.
  validateSearch: (s: Record<string, unknown>): AccountDetailSearch => ({ tab: oneOf(s.tab, ['failures', 'config', 'attempts', 'requests'] as const) as AccountDetailSearch['tab'], ev: text(s.ev) }),
  beforeLoad: ({ search, params }) => {
    const tab = search.tab as string | undefined
    if (tab === 'attempts' || tab === 'requests') throw redirect({ to: '/calls', search: { account: params.id }, replace: true })
  },
  component: AccountDetailPage,
})

/** The detail of an account whose ID reads as the add page (`new`, `New`): the same page under a path of its own. */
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

const OLD_SECTIONS: Record<string, SettingsSection> = { runtime: 'gateway', proxy: 'gateway', console: 'gateway', reload: 'gateway', gateway: 'gateway', keys: 'keys', failure: 'policies', modes: 'policies', policies: 'policies', plugins: 'plugins' }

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

/** The window of the pages of a member: the old `range` word was never theirs. */
const MY_WINDOW = ['period', 'from', 'to'] as const

/** The workspace of the signed-in user; `/my/` is the same address. */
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

/** The static path of every name that is not a safe path segment, a personal project's `~name` included. */
const myProjectByNameRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: 'my/projects/by-name',
  validateSearch: myProjectSearch,
  beforeLoad: ({ search }) => {
    if (search.name === 'none') throw redirect(toCalls(search, '/my/calls'))
  },
  component: gated(MY_PROJECTS_GATE, MyProjectPage),
})

/** What the address of the user's own calls may hold: the filters their route knows, and the page's own state. An account, an adapter or a pool event is not theirs to ask about. */
const MY_CALLS_ADDRESS = [
  ...MY_WINDOW, 'result', 'outcome', 'reason', 'stop', 'code', 'code_missing', 'category', 'mark', 'admission', 'model', 'candidate_model', 'project', 'declared_project', 'key_id', 'policy', 'policy_source',
  'deadline_source', 'call_kind', 'protocol', 'ingress', 'session', 'call_id', 'status', 'upstream_status', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'failed', 'switched', 'phase', 'sort_by', 'order', 'page', 'group',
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

/** First set-up: there only while the gateway has no administrator. */
const bootstrapRoute = createRoute({ getParentRoute: () => rootRoute, path: 'bootstrap', component: BootstrapPage })

/** A password that has to change: there only while the session asks for it. */
const changePasswordRoute = createRoute({ getParentRoute: () => rootRoute, path: 'change-password', component: ChangePasswordPage })

/** The shared components on one page (not in the navigation). */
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

/**
 * `search.strict`: keys a route does not validate are dropped from the URL, so
 * an old link (`range=12h`, `noProject=1`) lands on the new keys only.
 */
export const router = createRouter({ routeTree, basepath: '/admin', defaultPreload: false, defaultErrorComponent: PageFailed, scrollRestoration: true, search: { strict: true }, parseSearch: parseSearchString, stringifySearch: stringifySearchRecord })

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

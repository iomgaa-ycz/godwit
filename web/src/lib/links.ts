// Links between pages. A link that opens counted pages carries the current
// window (`period`, or an explicit `from`/`to`), so the number you click and
// the list it opens count over the same span. Build every in-app link here
// and render it with AppLinkTo (or NumLink, ProjectName, CallLink).

export type SearchValue = string | number | boolean | null | undefined
export type Search = Record<string, SearchValue>

export interface AppLink {
  to: string
  params?: Record<string, string>
  search: Record<string, string | number>
  hash?: string
}

/** The window in the current URL (`period`, `from`, `to`). */
export function currentWindow(): { period?: '24h' | '7d'; from?: number; to?: number } {
  try {
    const p = new URLSearchParams(window.location.search)
    const period = p.get('period')
    const rawFrom = p.get('from') ?? ''
    const rawTo = p.get('to') ?? ''
    const whole = (v: string): boolean => /^[1-9][0-9]{0,14}$/.test(v) && Number.isSafeInteger(Number(v))
    const span = whole(rawFrom) && whole(rawTo) && Number(rawFrom) < Number(rawTo) && Number(rawTo) <= 253_402_300_799_999
    return {
      ...(period === '24h' || period === '7d' ? { period } : {}),
      ...(span ? { from: Number(rawFrom), to: Number(rawTo) } : {}),
    }
  } catch {
    return {}
  }
}

function clean(search: Search): Record<string, string | number> {
  const out: Record<string, string | number> = {}
  for (const [k, v] of Object.entries(search)) {
    if (v == null || v === false || v === '') continue
    out[k] = v === true ? 1 : v
  }
  return out
}

/**
 * Link to `to` with `search`. `carry` (default: the window in the current
 * URL) fills keys the search leaves undefined; an explicit null drops a
 * carried key; a new `period` drops a carried from/to.
 */
export function linkTo(to: string, search: Search = {}, params?: Record<string, string>, carry: Search = currentWindow()): AppLink {
  const merged: Search = { ...carry }
  for (const [k, v] of Object.entries(search)) if (v !== undefined) merged[k] = v
  if (search.period != null && search.from == null) {
    merged.from = undefined
    merged.to = undefined
  }
  if (search.from != null) merged.period = undefined
  return { to, ...(params ? { params } : {}), search: clean(merged) }
}

/** A link without the window (pages that do not count over one). */
export const plainLink = (to: string, search: Search = {}, params?: Record<string, string>): AppLink => linkTo(to, search, params, {})

/** A project name that is one safe path segment: letters, digits, `_` and `-`, not `none`, not `by-name` in any case. */
export const isPathSafeProject = (name: string): boolean => /^[A-Za-z0-9_-]+$/.test(name) && name.toLowerCase() !== 'by-name' && name !== 'none'

/**
 * Project detail. A safe name has its own path; every other name goes through
 * the one static path with the name in the query, so `.`, `..`, `a/b` and
 * names with dots survive a refresh. `null` (or `none`) is the calls that
 * named no project: the calls list for that group.
 */
export function projectLink(project: string | null, search: Search = {}): AppLink {
  if (project == null || project === 'none') return linkTo('/calls', { ...search, project: 'none' })
  if (isPathSafeProject(project)) return linkTo('/projects/$name', search, { name: project })
  return linkTo('/projects/by-name', { ...search, name: project })
}

/** 被拒的调用: calls refused because they named no project, or one their key may not report. */
export function refusedLink(search: Search = {}): AppLink {
  return linkTo('/calls/refused', search)
}

/** A call by its identity: the id in the path, the process start (nine digits, as the record gave it) in the query. */
export function callLink(id: string, process?: string | null): AppLink {
  return plainLink('/calls/$id', process ? { process } : {}, { id })
}

/** The calls list with exactly these filters; it carries the current window unless the filters are the running calls, which have none. */
export function callsLink(search: Search = {}): AppLink {
  return linkTo('/calls', search, undefined, search.result === 'running' || search.period != null || search.from != null ? {} : currentWindow())
}

/** The page the reader is on, with the event panel opened on `id`: the same path and query, plus `ev`. */
export function eventSheetLink(id: string, at: { pathname: string; search: Search }): AppLink {
  return plainLink(at.pathname, { ...at.search, ev: id })
}

/** An ID that reads as the add page (`new` in any case) cannot sit in `/accounts/$id`; its detail has a path of its own. */
export const isReservedAccountId = (id: string): boolean => id.toLowerCase() === 'new'

export function accountLink(id: string, search: Search = {}): AppLink {
  return plainLink(isReservedAccountId(id) ? '/accounts/$id/detail' : '/accounts/$id', search, { id })
}

export function accountEditLink(id: string): AppLink {
  return plainLink('/accounts/$id/edit', {}, { id })
}

export type SettingsSection = 'policies' | 'keys' | 'plugins' | 'gateway'

export function settingsLink(section: SettingsSection, search: Search = {}): AppLink {
  return plainLink('/settings', { section, ...search })
}

export type TeamTab = 'groups' | 'members' | 'projects'

/** The team's page, on one of its tabs; `at` names the group, user or project it opens with. */
export const teamLink = (tab?: TeamTab, at: { group?: string; user?: string; project?: string } = {}): AppLink => plainLink('/team', { tab, ...at })

/** The keys of the team, with one of them chosen. */
export const keysLink = (keyId?: string, search: Search = {}): AppLink => plainLink('/keys', { ...search, key: keyId })

/** The signed-in user's own workspace. */
export const myHomeLink = (): AppLink => plainLink('/my')
export const myKeysLink = (keyId?: string, search: Search = {}): AppLink => plainLink('/my/keys', { ...search, key: keyId })
export const myProjectsLink = (): AppLink => linkTo('/my/projects')

/** One of the user's own projects, by the same rule as `projectLink`: a personal project (`~name`) and every other name that is no safe segment go through the query. */
export function myProjectLink(project: string | null, search: Search = {}): AppLink {
  if (project == null || project === 'none') return linkTo('/my/calls', { ...search, project: 'none' })
  if (isPathSafeProject(project)) return linkTo('/my/projects/$name', search, { name: project })
  return linkTo('/my/projects/by-name', { ...search, name: project })
}

/** The user's own calls with exactly these filters, over the current window by the same rule as `callsLink`. */
export const myCallsLink = (search: Search = {}): AppLink => ({ ...callsLink(search), to: '/my/calls' })

export const myCallLink = (id: string, process?: string | null): AppLink => ({ ...callLink(id, process), to: '/my/calls/$id' })

/** A plain href (tooltips, copy, anchors outside the router). */
export function hrefOf(link: AppLink): string {
  let path = link.to
  for (const [k, v] of Object.entries(link.params ?? {})) path = path.split('$' + k).join(encodeURIComponent(v))
  const qs = new URLSearchParams(Object.entries(link.search).map(([k, v]) => [k, String(v)])).toString()
  const base = import.meta.env.BASE_URL
  const prefix = base.endsWith('/') ? base : `${base}/`
  return `${prefix}${path.replace(/^\//, '')}${qs ? `?${qs}` : ''}${link.hash ? `#${link.hash}` : ''}`
}

export function withHash(link: AppLink, hash: string): AppLink {
  return { ...link, hash }
}

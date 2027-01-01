export type SearchValue = string | number | boolean | null | undefined
export type Search = Record<string, SearchValue>

export interface AppLink {
  to: string
  params?: Record<string, string>
  search: Record<string, string | number>
  hash?: string
}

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

export const plainLink = (to: string, search: Search = {}, params?: Record<string, string>): AppLink => linkTo(to, search, params, {})

export const isPathSafeProject = (name: string): boolean => /^[A-Za-z0-9_-]+$/.test(name) && name.toLowerCase() !== 'by-name' && name !== 'none'

export function projectLink(project: string | null, search: Search = {}): AppLink {
  if (project == null || project === 'none') return linkTo('/calls', { ...search, project: 'none' })
  if (isPathSafeProject(project)) return linkTo('/projects/$name', search, { name: project })
  return linkTo('/projects/by-name', { ...search, name: project })
}

export function refusedLink(search: Search = {}): AppLink {
  return linkTo('/calls/refused', search)
}

export function callLink(id: string, process?: string | null): AppLink {
  return plainLink('/calls/$id', process ? { process } : {}, { id })
}

export function callsLink(search: Search = {}): AppLink {
  return linkTo('/calls', search, undefined, search.result === 'running' || search.period != null || search.from != null ? {} : currentWindow())
}

export function eventSheetLink(id: string, at: { pathname: string; search: Search }): AppLink {
  return plainLink(at.pathname, { ...at.search, ev: id })
}

export const isReservedAccountId = (id: string): boolean => id.toLowerCase() === 'new'

export function accountLink(id: string, search: Search = {}): AppLink {
  return plainLink(isReservedAccountId(id) ? '/accounts/$id/detail' : '/accounts/$id', search, { id })
}

export function accountEditLink(id: string): AppLink {
  return plainLink('/accounts/$id/edit', {}, { id })
}

export type SettingsSection = 'policies' | 'keys' | 'plugins' | 'gateway' | 'pricing'

export function settingsLink(section: SettingsSection, search: Search = {}): AppLink {
  return plainLink('/settings', { section, ...search })
}

const UNPRICED = 'unpriced'

export const unpricedPricesLink = (): AppLink => withHash(settingsLink('pricing'), UNPRICED)
export const wantsUnpriced = ({ hash }: { hash: string }): boolean => hash === UNPRICED

export type TeamTab = 'groups' | 'members' | 'projects'

export const teamLink = (tab?: TeamTab, at: { group?: string; user?: string; project?: string } = {}): AppLink => plainLink('/team', { tab, ...at })

export const keysLink = (keyId?: string, search: Search = {}): AppLink => plainLink('/keys', { ...search, key: keyId })

export const budgetsLink = (search: Search = {}): AppLink => plainLink('/budgets', search)

export const myHomeLink = (): AppLink => plainLink('/my')
export const myKeysLink = (keyId?: string, search: Search = {}): AppLink => plainLink('/my/keys', { ...search, key: keyId })
export const myProjectsLink = (): AppLink => linkTo('/my/projects')

export function myProjectLink(project: string | null, search: Search = {}): AppLink {
  if (project == null || project === 'none') return linkTo('/my/calls', { ...search, project: 'none' })
  if (isPathSafeProject(project)) return linkTo('/my/projects/$name', search, { name: project })
  return linkTo('/my/projects/by-name', { ...search, name: project })
}

export const myCallsLink = (search: Search = {}): AppLink => ({ ...callsLink(search), to: '/my/calls' })

export const myCallLink = (id: string, process?: string | null): AppLink => ({ ...callLink(id, process), to: '/my/calls/$id' })

const GAP_FILTERS = {
  unpriced_calls: { pricing_status: 'unpriced' },
  list_unpriced_calls: { list_unpriced: true },
  cost_missing_calls: { cost_missing: true },
} as const satisfies Record<string, Search>

export type PricingGap = keyof typeof GAP_FILTERS
export type MyPricingGap = Exclude<PricingGap, 'unpriced_calls'>

export const pricingGapLink = (gap: PricingGap, search: Search = {}): AppLink => callsLink({ ...search, ...GAP_FILTERS[gap] })
export const myPricingGapLink = (gap: MyPricingGap, search: Search = {}): AppLink => ({ ...pricingGapLink(gap, search), to: '/my/calls' })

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

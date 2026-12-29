// What a key may do, worked out the way the gateway does (ADR-0297): what a
// form may offer in each of its modes, the fields it sends, and what a derived
// key leaves out of the one above it. The gateway checks all of it again.

import type { KeyAccessFields, ModelAccess, MyKeyDetail } from '../../data'
import { allowsAccount, allowsModel } from '../../data/views/rules'
import { insideOf, parseNetwork } from './network'

/** A key as the team's list or its owner's own tells it: the owner's names no prefix and no user, the team's no lost entries. */
export type KeyItem = Omit<MyKeyDetail, 'has_revoked_entries'> & Partial<Pick<MyKeyDetail, 'has_revoked_entries'>> & { prefix?: string; owner_username?: string }

export type NoProject = 'reject' | 'personal' | 'allow'
/** create: a new key; derive: one below `base`; adjust: an administrator's change either way; narrow: its owner's, only ever less. */
export type KeyMode = 'create' | 'derive' | 'adjust' | 'narrow'

/** What the owner of the key may use at all, which is what a form offers before the limits of a key. */
export interface KeyChoices {
  /** Project names, the owner's personal one (`~name`) among them. */
  projects: readonly string[]
  models: readonly string[]
  source_tags: readonly string[]
  /** Shared accounts with their source tags; for a member, those of `/my/sources` with the tags that matched. */
  accounts: readonly { id: string; source_tags: readonly string[] }[]
}

export const isPersonal = (project: string): boolean => project.startsWith('~')
export const isUnlimited = (a: { all?: boolean } | null | undefined): boolean => a === null || a === undefined || a.all === true
const same = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase()
const union = (...lists: readonly (readonly string[])[]): string[] => [...new Set(lists.flat())]
const sameSet = (a: readonly string[], b: readonly string[]): boolean => new Set(a).size === new Set(b).size && a.every((v) => b.includes(v))

/** The projects a call under `key` may end up in; `personal` is the owner's personal project where it is known. */
const projectsOf = (key: KeyItem, personal: readonly string[]): string[] => (key.bound_project !== null ? [key.bound_project] : union(key.projects, key.no_project === 'personal' ? personal : []))

/** What one form may offer. */
export interface KeyBounds {
  projects: string[]
  models: string[]
  source_tags: string[]
  accounts: string[]
  noProject: NoProject[]
  /** Whether the key names one project or a list, once that can no longer be chosen. */
  kind: 'bound' | 'list' | null
  /** The access of the key is a list and may only lose entries, so "no limit" is not on offer. */
  modelsStay: boolean
  sourcesStay: boolean
  /** The key may not outlive this instant, nor answer beyond these ranges. */
  latest: string | null
  networks: string[]
  /** A key above this one: without a limit of its own, it takes the one of that key. */
  inherits: boolean
}

/**
 * `base` is the key above for `derive` and the key itself for `adjust` and
 * `narrow`; `parent` is the key above that one. What the key has now is always
 * offered, so that what its owner has lost since can be seen and taken off.
 */
export function boundsOf(mode: KeyMode, offered: KeyChoices, base: KeyItem | null = null, parent: KeyItem | null = null): KeyBounds {
  const above = mode === 'derive' ? base : parent
  const narrow = mode === 'narrow' ? base : null
  const now = mode === 'adjust' || mode === 'narrow' ? base : null
  const outer = [above, narrow].filter((k) => k !== null)
  const personal = offered.projects.filter(isPersonal)
  const listed = (a: ModelAccess | null) => a?.models ?? []
  return {
    projects: union(offered.projects.filter((p) => outer.every((k) => projectsOf(k, personal).includes(p))), now?.projects ?? [], now?.bound_project ? [now.bound_project] : []),
    models: union(offered.models.filter((m) => outer.every((k) => allowsModel(k.model_access, m))), listed(now?.model_access ?? null)),
    source_tags: union(offered.source_tags.filter((tag) => outer.every((k) => isUnlimited(k.source_access) || (k.source_access?.source_tags ?? []).includes(tag))), now?.source_access?.source_tags ?? []),
    accounts: union(
      offered.accounts.filter((a) => (above === null || allowsAccount(above.source_access, a)) && (narrow === null || isUnlimited(narrow.source_access) || (narrow.source_access?.accounts ?? []).includes(a.id))).map((a) => a.id),
      now?.source_access?.accounts ?? [],
    ),
    noProject: (['reject', 'personal', 'allow'] as const).filter((v) => {
      if (v === 'reject' || v === now?.no_project) return true
      if (narrow !== null) return false
      if (above === null) return true
      return v === 'allow' ? above.no_project === 'allow' : above.no_project === 'personal' || projectsOf(above, personal).some(isPersonal)
    }),
    kind: now !== null ? (now.bound_project === null ? 'list' : 'bound') : above !== null && above.bound_project !== null ? 'bound' : null,
    modelsStay: narrow !== null && !isUnlimited(narrow.model_access),
    sourcesStay: narrow !== null && !isUnlimited(narrow.source_access),
    latest: narrow?.expires_at ?? null,
    networks: narrow?.allowed_cidrs ?? [],
    inherits: above !== null,
  }
}

export const LIFETIMES = ['keep', 'never', '30', '90', '365', 'custom'] as const
export type Lifetime = (typeof LIFETIMES)[number]

/** What the form holds. `models` and `sources` are null for no limit of the key's own. */
export interface KeyDraft {
  name: string
  kind: 'bound' | 'list'
  bound: string
  projects: readonly string[]
  noProject: NoProject
  models: readonly string[] | null
  sources: { source_tags: readonly string[]; accounts: readonly string[] } | null
  life: Lifetime
  /** The value of a `datetime-local` input, for `custom`. */
  until: string
  /** One address or range a line. */
  networks: string
}

export function draftOf(mode: KeyMode, bounds: KeyBounds, base: KeyItem | null, project?: string): KeyDraft {
  const now = mode === 'adjust' || mode === 'narrow' ? base : null
  if (now === null) {
    const first = project !== undefined && bounds.projects.includes(project) ? project : bounds.projects.length === 1 ? bounds.projects[0] : ''
    return { name: '', kind: bounds.kind ?? 'bound', bound: first ?? '', projects: first ? [first] : [], noProject: 'reject', models: null, sources: null, life: 'never', until: '', networks: '' }
  }
  return {
    name: now.name,
    kind: now.bound_project === null ? 'list' : 'bound',
    bound: now.bound_project ?? '',
    projects: now.projects,
    noProject: now.no_project ?? 'reject',
    models: isUnlimited(now.model_access) ? null : (now.model_access?.models ?? []),
    sources: isUnlimited(now.source_access) ? null : { source_tags: now.source_access?.source_tags ?? [], accounts: now.source_access?.accounts ?? [] },
    life: 'keep',
    until: '',
    networks: now.allowed_cidrs.join('\n'),
  }
}

const DAY = 86_400_000
/** When the key ends: undefined to leave it as it is, null for never, NaN for a date that is not one. */
export function endOf(draft: Pick<KeyDraft, 'life' | 'until'>, now: number): number | null | undefined {
  if (draft.life === 'keep') return undefined
  if (draft.life === 'never') return null
  return draft.life === 'custom' ? new Date(draft.until).getTime() : now + Number(draft.life) * DAY
}
const instant = (ms: number): string => new Date(ms).toISOString()
/** The entries of the address field, blank lines and repeats left out. */
export const linesOf = (text: string): string[] => union(text.split(/[\n,]/).map((l) => l.trim()).filter((l) => l !== ''))

/** What is sent: for a new key what was set, for one that is there what changed. */
export function fieldsOf(mode: KeyMode, draft: KeyDraft, base: KeyItem | null, now: number): KeyAccessFields {
  const old = mode === 'adjust' || mode === 'narrow' ? base : null
  const out: KeyAccessFields = {}
  if (draft.kind === 'bound') {
    if (draft.bound !== (old?.bound_project ?? '')) out.bound_project = draft.bound
  } else {
    if (old === null || !sameSet(draft.projects, old.projects)) out.projects = [...draft.projects]
    if (old === null || draft.noProject !== old.no_project) out.no_project = draft.noProject
  }
  const models = old === null || isUnlimited(old.model_access) ? null : (old.model_access?.models ?? [])
  if (draft.models === null ? models !== null : models === null || !sameSet(draft.models, models)) out.model_access = draft.models === null ? null : { models: [...draft.models] }
  const sources = old === null || isUnlimited(old.source_access) ? null : old.source_access
  if (draft.sources === null) {
    if (sources !== null) out.source_access = null
  } else if (sources === null || !sameSet(draft.sources.source_tags, sources.source_tags ?? []) || !sameSet(draft.sources.accounts, sources.accounts ?? [])) {
    out.source_access = { source_tags: [...draft.sources.source_tags], accounts: [...draft.sources.accounts] }
  }
  const end = endOf(draft, now)
  if (typeof end === 'number') {
    if (!Number.isNaN(end)) out.expires_at = instant(end)
  } else if (end === null && old !== null && old.expires_at !== null) out.expires_at = null
  const networks = linesOf(draft.networks)
  if (!sameSet(networks, old?.allowed_cidrs ?? [])) out.allowed_cidrs = networks
  return out
}

const NAME_MAX = 128
export type KeyProblem = 'nameLong' | 'nameMissing' | 'projectMissing' | 'projectsMissing' | 'modelsMissing' | 'sourcesMissing' | 'untilMissing' | 'untilPast' | 'untilLater' | 'networkBad' | 'networkWider'
export interface KeyProblems {
  name?: KeyProblem
  project?: KeyProblem
  models?: KeyProblem
  sources?: KeyProblem
  expires?: KeyProblem
  networks?: KeyProblem
}

/** Why the draft cannot be sent, by the field that has to change. A field left as the key has it is no problem. */
export function problemsOf(mode: KeyMode, draft: KeyDraft, bounds: KeyBounds, fields: KeyAccessFields, now: number): KeyProblems {
  const out: KeyProblems = {}
  const name = draft.name.trim()
  if (mode === 'create' || mode === 'derive') {
    if (name === '') out.name = 'nameMissing'
    else if ([...name].length > NAME_MAX) out.name = 'nameLong'
  }
  if (draft.kind === 'bound') {
    if (draft.bound === '') out.project = 'projectMissing'
  } else if ((fields.projects !== undefined || fields.no_project !== undefined) && draft.projects.length === 0 && draft.noProject === 'reject') out.project = 'projectsMissing'
  if (fields.model_access && !fields.model_access.models?.length) out.models = 'modelsMissing'
  if (fields.source_access && !fields.source_access.source_tags?.length && !fields.source_access.accounts?.length) out.sources = 'sourcesMissing'
  const end = endOf(draft, now)
  if (typeof end === 'number') {
    if (Number.isNaN(end)) out.expires = 'untilMissing'
    else if (end <= now) out.expires = 'untilPast'
    else if (bounds.latest !== null && end > Date.parse(bounds.latest)) out.expires = 'untilLater'
  }
  const networks = linesOf(draft.networks)
  if (networks.some((n) => parseNetwork(n) === null)) out.networks = 'networkBad'
  else if (fields.allowed_cidrs !== undefined && bounds.networks.length > 0 && (networks.length === 0 || networks.some((n) => !insideOf(n, bounds.networks)))) out.networks = 'networkWider'
  return out
}

/** One list of a derived key beside the same list of the key above. Null is no limit. */
export interface Narrowing {
  own: string[] | null
  above: string[] | null
  /** In the list above and not in the key's own. */
  left: string[]
  /** In the key's own list although the key above no longer allows it: it does nothing. */
  idle: string[]
}
const compare = (own: string[] | null, above: string[] | null, eq: (a: string, b: string) => boolean = (a, b) => a === b): Narrowing => ({
  own,
  above,
  left: own === null || above === null ? [] : above.filter((v) => !own.some((o) => eq(o, v))),
  idle: own === null || above === null ? [] : own.filter((v) => !above.some((o) => eq(o, v))),
})
const list = (limit: { all?: boolean } | null, of: readonly string[] | undefined): string[] | null => (isUnlimited(limit) ? null : [...(of ?? [])])

/** What `key` leaves out of `parent`, list by list. Accounts the key above allows by a tag are not told apart from ones it lost, so they are never called idle then. */
export function narrowingOf(key: KeyItem, parent: KeyItem | null): Record<'projects' | 'models' | 'source_tags' | 'accounts', Narrowing> {
  const own = projectsOf(key, [])
  const above = parent?.source_access ?? null
  const accounts = compare(list(key.source_access, key.source_access?.accounts), list(above, above?.accounts))
  return {
    projects: compare(own, parent === null ? null : projectsOf(parent, own.filter(isPersonal))),
    models: compare(list(key.model_access, key.model_access?.models), list(parent?.model_access ?? null, parent?.model_access?.models), same),
    source_tags: compare(list(key.source_access, key.source_access?.source_tags), list(above, above?.source_tags)),
    accounts: above?.source_tags?.length ? { ...accounts, idle: [] } : accounts,
  }
}

/** The accounts of `pool` that the key, the key above it and its owner all reach; `ownerAccounts` are the IDs of the owner's, left out where the pool is theirs already. */
export const accountsInScope = <T extends { id: string; source_tags: readonly string[] }>(pool: readonly T[], key: KeyItem, parent: KeyItem | null = null, ownerAccounts?: ReadonlySet<string>): T[] =>
  pool.filter((a) => (ownerAccounts === undefined || ownerAccounts.has(a.id)) && allowsAccount(key.source_access, a) && (parent === null || allowsAccount(parent.source_access, a)))

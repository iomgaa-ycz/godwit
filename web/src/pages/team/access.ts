// What a person ticks on the team page, and the bodies the ticks come to. A
// write names only what changed; the lists behind "all" stay ticked, so going
// back to them loses nothing.

import type { ModelAccess, SourceAccess, TeamGroup, TeamUser, UpdateGroupBody, UserAccessBody } from '../../data'
import { allowsAccount, allowsModel, type PoolAccount, poolModels } from '../../data/views/rules'

export interface SourcePick {
  all: boolean
  source_tags: string[]
  accounts: string[]
}
export interface ModelPick {
  all: boolean
  models: string[]
}

export const sourcePick = (a: SourceAccess | null): SourcePick => ({ all: a?.all === true, source_tags: [...(a?.source_tags ?? [])], accounts: [...(a?.accounts ?? [])] })
export const modelPick = (a: ModelAccess | null): ModelPick => ({ all: a?.all === true, models: [...(a?.models ?? [])] })

const sorted = (list: readonly string[]): string[] => [...new Set(list)].sort()
export const sourceBody = (p: SourcePick): SourceAccess => (p.all ? { all: true } : { source_tags: sorted(p.source_tags), accounts: sorted(p.accounts) })
export const modelBody = (p: ModelPick): ModelAccess => (p.all ? { all: true } : { models: sorted(p.models) })

const same = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b)
const sameSources = (a: SourceAccess | null, b: SourceAccess | null): boolean => (a === null || b === null ? a === b : same(sourceBody(sourcePick(a)), sourceBody(sourcePick(b))))
const sameModels = (a: ModelAccess | null, b: ModelAccess | null): boolean => (a === null || b === null ? a === b : same(modelBody(modelPick(a)), modelBody(modelPick(b))))

// ---------------------------------------------------------------------------
// A group

/** What was changed of a group and not saved; the rest is read from the group as it is now. */
export interface GroupEdits {
  sources?: SourcePick
  models?: ModelPick
  /** User IDs. */
  members?: string[]
}
export interface GroupDraft {
  sources: SourcePick
  models: ModelPick
  members: string[]
}

export const groupDraft = (g: TeamGroup, e: GroupEdits = {}): GroupDraft => ({ sources: e.sources ?? sourcePick(g.source_access), models: e.models ?? modelPick(g.model_access), members: e.members ?? g.members.map((m) => m.user_id) })

export function groupPatch(g: TeamGroup, d: GroupDraft): Omit<UpdateGroupBody, 'name'> {
  const patch: Omit<UpdateGroupBody, 'name'> = {}
  const sources = sourceBody(d.sources)
  const models = modelBody(d.models)
  if (!sameSources(g.source_access, sources)) patch.source_access = sources
  if (!sameModels(g.model_access, models)) patch.model_access = models
  if (!same(sorted(g.members.map((m) => m.user_id)), sorted(d.members))) patch.members = sorted(d.members)
  return patch
}

export const isEmpty = (patch: object): boolean => Object.keys(patch).length === 0

/** How many entries a list gained and lost. */
export interface Delta {
  add: number
  del: number
}
const delta = (from: readonly string[], to: readonly string[]): Delta => ({ add: to.filter((x) => !from.includes(x)).length, del: from.filter((x) => !to.includes(x)).length })
const moved = (d: Delta): boolean => d.add + d.del > 0

export type Change = { of: 'tags' | 'accounts' | 'models' | 'members'; delta: Delta } | { of: 'allSources' | 'allModels' | 'listedSources' } | { of: 'listedModels'; n: number }

/** The changes a save would make, in the order the page lists them. */
export function groupChanges(g: TeamGroup, d: GroupDraft): Change[] {
  const patch = groupPatch(g, d)
  const out: Change[] = []
  const lists = (of: 'tags' | 'accounts' | 'models' | 'members', from: readonly string[], to: readonly string[]): void => {
    const diff = delta(from, to)
    if (moved(diff)) out.push({ of, delta: diff })
  }
  if (patch.source_access) {
    if (d.sources.all) out.push({ of: 'allSources' })
    else {
      if (g.source_access.all) out.push({ of: 'listedSources' })
      lists('tags', g.source_access.source_tags ?? [], d.sources.source_tags)
      lists('accounts', g.source_access.accounts ?? [], d.sources.accounts)
    }
  }
  if (patch.model_access) {
    if (d.models.all) out.push({ of: 'allModels' })
    else if (g.model_access.all) out.push({ of: 'listedModels', n: d.models.models.length })
    else lists('models', g.model_access.models ?? [], d.models.models)
  }
  if (patch.members) lists('members', g.members.map((m) => m.user_id), d.members)
  return out
}

// ---------------------------------------------------------------------------
// One user's own additions and limits

export type UserAccess = Pick<TeamUser, 'extra_sources' | 'extra_models' | 'restrict_sources' | 'restrict_models'>
export type UserEdits = Partial<UserAccess>
export const SOURCE_FIELDS = ['extra_sources', 'restrict_sources'] as const
export const MODEL_FIELDS = ['extra_models', 'restrict_models'] as const

/** The settings that changed. An administrator has no additions, so an edit left from before the user became one is dropped. */
export function userPatch(u: TeamUser, e: UserEdits): Omit<UserAccessBody, 'id'> {
  const patch: Omit<UserAccessBody, 'id'> = {}
  for (const f of SOURCE_FIELDS) {
    const next = e[f]
    if (next !== undefined && !(u.role === 'admin' && f === 'extra_sources') && !sameSources(u[f], next)) patch[f] = next === null ? null : sourceBody(sourcePick(next))
  }
  for (const f of MODEL_FIELDS) {
    const next = e[f]
    if (next !== undefined && !(u.role === 'admin' && f === 'extra_models') && !sameModels(u[f], next)) patch[f] = next === null ? null : modelBody(modelPick(next))
  }
  return patch
}

// ---------------------------------------------------------------------------
// The canvas

/** The nodes that stand for what is not a tag: the accounts named one by one, and every account. */
export const NAMED = '@accounts'
export const EVERY = '@all'

export interface TagNode {
  tag: string
  /** How many accounts carry it now. */
  accounts: number
  on: boolean
}
export interface ModelNode {
  model: string
  /** How many accounts of the pool that the group has serve it; 0 when it may not call the model. */
  accounts: number
  /** Why it cannot be called: no account of the group serves it, or the group's models leave it out. */
  off: 'source' | 'model' | null
}
export interface Edge {
  from: string
  model: string
  on: boolean
}
export interface Canvas {
  tags: TagNode[]
  models: ModelNode[]
  edges: Edge[]
  /** The accounts of the pool the group has. */
  accounts: number
}

/** What the canvas shows: the live tags and those the group still names, the models of the pool, and which leads to which. */
export function canvasOf(pool: readonly PoolAccount[], d: Pick<GroupDraft, 'sources' | 'models'>): Canvas {
  const access = sourceBody(d.sources)
  const allowed = modelBody(d.models)
  const has = pool.filter((a) => allowsAccount(access, a))
  const servedBy = (list: readonly PoolAccount[], model: string): number => list.filter((a) => allowsModel({ models: [...a.models] }, model)).length
  const names = sorted([...pool.flatMap((a) => a.source_tags), ...d.sources.source_tags])
  const tags = names.map((tag) => ({ tag, accounts: pool.filter((a) => a.source_tags.includes(tag)).length, on: d.sources.source_tags.includes(tag) }))
  const models = poolModels(pool).map((model): ModelNode => {
    const n = servedBy(has, model)
    const open = allowsModel(allowed, model)
    return { model, accounts: open ? n : 0, off: !open ? 'model' : n === 0 ? 'source' : null }
  })
  const from: { id: string; of: readonly PoolAccount[]; on: boolean }[] = [
    ...tags.map((n) => ({ id: n.tag, of: pool.filter((a) => a.source_tags.includes(n.tag)), on: n.on && !d.sources.all })),
    ...(d.sources.all ? [{ id: EVERY, of: pool, on: true }] : d.sources.accounts.length > 0 ? [{ id: NAMED, of: pool.filter((a) => d.sources.accounts.includes(a.id)), on: true }] : []),
  ]
  const edges = from.flatMap((s) => models.filter((m) => servedBy(s.of, m.model) > 0).map((m) => ({ from: s.id, model: m.model, on: s.on && m.off !== 'model' })))
  return { tags, models, edges, accounts: has.length }
}

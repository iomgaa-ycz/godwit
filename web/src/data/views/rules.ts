import type { Config, ModelAccess, SourceAccess, TeamGroup, TeamProject, TeamUser } from '../contract'
import { modelKey } from './accounts'
import { byokOf, ENGINE_STALL_MS, fullOf, parseGoDuration } from './settings'

type ProjectConfig = Config['projects'][number]
type PolicyTable = Config['policies'][number]['table']

const STANDARD = 'standard'

export interface Patience {
  full: 'end' | 'wait'
  stallMs: number
  coolMs: number | null
}

export type PolicyRule = { written: true; name: string; patience: Patience; refused: string[]; snippet: string } | { written: false; modes: string[] }

export type DeadlineRule = { written: true; kind: 'none' | 'dur'; ms: number; snippet: string } | { written: false }

export interface ConcurrencyRule {
  max: number | null
  limit: number | null
  waitS: number | null
  snippet: string | null
  exempt: string[]
  allExempt: boolean
}

export type KeysRule = { kind: 'unlisted'; error: 'no_service' | 'interface_mismatch' | 'failed' | 'unknown' } | { kind: 'listed'; complete: boolean; ids: string[]; snippet: string | null }

export interface ProjectRules {
  listed: boolean
  origin: Origin | null
  accounts: { ids: string[]; snippet: string } | null
  models: { names: string[]; snippet: string } | null
  concurrency: ConcurrencyRule
  policy: PolicyRule
  deadline: DeadlineRule
  keys: KeysRule
  byokExempt: boolean
}

const PLAIN = /^[A-Za-z_][A-Za-z0-9._-]*$/
const RESERVED = /^(y|n|yes|no|true|false|on|off|null|~)$/i

const UNPRINTABLE = /[\x7f-\x9f\u2028\u2029\ufeff\ufffe\uffff]/g
const escaped = (c: string): string => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`

export const scalar = (s: string): string => (PLAIN.test(s) && !RESERVED.test(s) ? s : JSON.stringify(s).replace(UNPRINTABLE, escaped))

const list = (items: readonly string[]): string => `[${items.map(scalar).join(', ')}]`

export function configDuration(text: string): string {
  const ms = parseGoDuration(text)
  if (ms === null) return text
  if (ms === 0) return '0s'
  const h = Math.floor(ms / 3_600_000)
  const m = Math.floor((ms % 3_600_000) / 60_000)
  const s = (ms % 60_000) / 1000
  return `${h ? `${h}h` : ''}${m ? `${m}m` : ''}${s ? `${s}s` : ''}`
}

export function patienceOf(table: PolicyTable | undefined): Patience {
  const stall = table?.stall == null ? null : parseGoDuration(table.stall)
  const stallMs = stall ?? ENGINE_STALL_MS
  const wait = table?.round_wait_max
  const waitMs = wait == null ? null : wait === 'stall' ? stallMs : parseGoDuration(wait)
  return { full: fullOf(table?.on_full), stallMs, coolMs: waitMs === null ? null : Math.min(waitMs, stallMs) }
}

export function defaultModes(models: readonly string[] | null, config: Pick<Config, 'models'>): string[] {
  const own = (name: string) => config.models.find((m) => modelKey(m.model) === modelKey(name))?.policy ?? STANDARD
  const modes = models ? models.map(own) : [...config.models.map((m) => m.policy), STANDARD]
  return [...new Set(modes)].sort()
}

const KEYS_ERRORS: ReadonlySet<string> = new Set(['no_service', 'interface_mismatch', 'failed'])

function keysOf(name: string, config: Pick<Config, 'keys' | 'keys_listed' | 'keys_complete' | 'keys_error'>): KeysRule {
  if (!config.keys_listed) return { kind: 'unlisted', error: config.keys_error !== null && KEYS_ERRORS.has(config.keys_error) ? config.keys_error : 'unknown' }
  const naming = config.keys.filter((k) => k.projects.includes(name))
  const ids = [...new Set(naming.map((k) => k.id))]
  const listed = naming.filter((k) => k.source === 'static-keys')
  const shown = listed.slice(0, 3).map((k) => `# plugins › static-keys › config › keys › ${k.id.replace(/\s+/g, ' ')}\nprojects: ${list(k.projects)}`)
  const more = listed.length > 3 ? [`# +${listed.length - 3}`] : []
  return { kind: 'listed', complete: config.keys_complete, ids, snippet: listed.length > 0 ? [...shown, ...more].join('\n') : null }
}

export function projectRules(name: string, config: Pick<Config, 'projects' | 'policies' | 'models' | 'keys' | 'keys_listed' | 'keys_complete' | 'keys_error' | 'byok'>, team?: readonly TeamProject[]): ProjectRules {
  const p: ProjectConfig | undefined = config.projects.find((x) => x.name === name)
  const accounts = p?.accounts ? { ids: p.accounts, snippet: `accounts: ${list(p.accounts)}` } : null
  const models = p?.models ? { names: p.models, snippet: `models: ${list(p.models)}` } : null
  const tableOf = (m: string) => config.policies.find((x) => x.name === m)?.table
  const mode = p?.policy ?? null
  const refused = mode === null || models ? [] : config.models.filter((m) => m.policies !== null && !m.policies.includes(mode)).map((m) => m.model)
  const policy: PolicyRule = mode ? { written: true, name: mode, patience: patienceOf(tableOf(mode)), refused, snippet: `policy: ${scalar(mode)}` } : { written: false, modes: defaultModes(models?.names ?? null, config) }
  const caps: [string, number | null][] = [
    ['max_concurrency', p?.max_concurrency ?? null],
    ['queue_limit', p?.queue_limit ?? null],
    ['queue_wait', p?.queue_wait_s ?? null],
  ]
  const written = caps.filter(([, v]) => v !== null)
  const max = p?.max_concurrency ?? null
  const modes = policy.written ? [policy.name] : policy.modes
  const capped = !!max && (!!p?.queue_limit || !!p?.queue_wait_s)
  const exempt = capped ? modes.filter((m) => patienceOf(tableOf(m)).full === 'wait') : []
  const concurrency: ConcurrencyRule = {
    max,
    limit: p?.queue_limit ?? null,
    waitS: p?.queue_wait_s ?? null,
    snippet: written.length > 0 ? written.map(([k, v]) => `${k}: ${v}`).join('\n') : null,
    exempt,
    allExempt: exempt.length > 0 && exempt.length === modes.length,
  }
  let deadline: DeadlineRule = { written: false }
  if (p?.deadline) {
    const ms = p.deadline === 'none' ? 0 : parseGoDuration(p.deadline)
    deadline = { written: true, kind: ms === null || ms === 0 ? 'none' : 'dur', ms: ms ?? 0, snippet: `deadline: ${p.deadline === 'none' ? 'none' : configDuration(p.deadline)}` }
  }
  const keys = keysOf(name, config)
  const byok = config.keys.some((k) => k.projects.includes(name) && byokOf(config.byok, k.byok).allowed)
  return { listed: p !== undefined, origin: originOf(name, config.projects, team), accounts, models, concurrency, policy, deadline, keys, byokExempt: keys.kind === 'listed' && byok && (accounts !== null || !!max) }
}

export const projectsUsing = (mode: string, projects: Config['projects']): string[] => projects.filter((p) => p.policy === mode).map((p) => p.name)

export const listsNaming = (id: string, projects: Config['projects']): string[] => projects.filter((p) => p.accounts?.includes(id)).map((p) => p.name)

export const accountsSnippet = (ids: readonly string[], project = 'my-project'): string => `projects:\n  ${scalar(project)}:\n    accounts: ${list(ids)}`

export type Origin = TeamProject['origin']
export const originOf = (name: string, config: Config['projects'] | undefined, team?: readonly TeamProject[]): Origin | null =>
  team?.find((p) => p.name === name)?.origin ?? config?.find((p) => p.name === name)?.origin ?? null

export const isPersonalProject = (name: string | null): boolean => name !== null && name.startsWith('~')

export interface PoolAccount {
  id: string
  source_tags: readonly string[]
  models: readonly string[]
}

export interface Reach {
  account: (a: PoolAccount) => boolean
  model: (name: string) => boolean
}

export const allowsAccount = (access: SourceAccess | null, a: Pick<PoolAccount, 'id' | 'source_tags'>): boolean =>
  access === null || access.all === true || (access.accounts ?? []).includes(a.id) || (access.source_tags ?? []).some((tag) => a.source_tags.includes(tag))
const hasModel = (list: readonly string[], name: string): boolean => list.some((m) => modelKey(m) === modelKey(name))
export const allowsModel = (access: ModelAccess | null, name: string): boolean => access === null || access.all === true || hasModel(access.models ?? [], name)

export const OPEN: Reach = { account: () => true, model: () => true }

export const groupReach = (g: Pick<TeamGroup, 'source_access' | 'model_access'>): Reach => ({ account: (a) => allowsAccount(g.source_access, a), model: (m) => allowsModel(g.model_access, m) })

export function userReach(user: Pick<TeamUser, 'id' | 'role' | 'extra_sources' | 'restrict_sources' | 'extra_models' | 'restrict_models'>, groups: readonly Pick<TeamGroup, 'source_access' | 'model_access' | 'members'>[]): Reach {
  const own = groups.filter((g) => g.members.some((m) => m.user_id === user.id)).map(groupReach)
  const all = user.role === 'admin'
  return {
    account: (a) => (all || own.some((g) => g.account(a)) || (user.extra_sources !== null && allowsAccount(user.extra_sources, a))) && allowsAccount(user.restrict_sources, a),
    model: (m) => (all || own.some((g) => g.model(m)) || (user.extra_models !== null && allowsModel(user.extra_models, m))) && allowsModel(user.restrict_models, m),
  }
}

export const projectReach = (p: { accounts: readonly string[] | null; models: readonly string[] | null }): Reach => ({
  account: (a) => p.accounts === null || p.accounts.includes(a.id),
  model: (m) => p.models === null || hasModel(p.models, m),
})

export const keyReach = (...chain: { source_access: SourceAccess | null; model_access: ModelAccess | null }[]): Reach => allOf(...chain.map((k) => ({ account: (a: PoolAccount) => allowsAccount(k.source_access, a), model: (m: string) => allowsModel(k.model_access, m) })))

export const allOf = (...layers: Reach[]): Reach => ({ account: (a) => layers.every((l) => l.account(a)), model: (m) => layers.every((l) => l.model(m)) })

export interface Route {
  account: PoolAccount
  model: string
}

export function poolModels(pool: readonly PoolAccount[]): string[] {
  const byKey = new Map<string, string>()
  for (const a of pool) for (const m of a.models) if (!byKey.has(modelKey(m))) byKey.set(modelKey(m), m)
  return [...byKey].sort(([a], [b]) => (a < b ? -1 : 1)).map(([, name]) => name)
}

export const routesOf = (pool: readonly PoolAccount[]): Route[] => poolModels(pool).flatMap((model) => pool.filter((a) => hasModel(a.models, model)).map((account) => ({ account, model })))

export function litRoutes(routes: readonly Route[], reach: Reach): { lit: boolean[]; models: number } {
  const lit = routes.map((r) => reach.account(r.account) && reach.model(r.model))
  return { lit, models: new Set(routes.filter((_, i) => lit[i]).map((r) => modelKey(r.model))).size }
}

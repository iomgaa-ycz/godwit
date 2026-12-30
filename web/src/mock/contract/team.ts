import type { AdminApi } from '../../data/api'
import type { AccountRow, CallRow, IssuedKey, IssuedMyKey, KeyAccessFields, ModelAccess, MyCallDetail, MyCallRow, MyCallsStatsAnswer, MyKeyDetail, MyProject, MySource, SourceAccess, StatsBucket, StatsGroup, StatsMetrics, TeamGroup, TeamKey, TeamProject, TeamUser } from '../../data/contract'
import { callAnswer, callsAnswer, PRICING_OFF, statsAnswer, type PricingBook, type RowView } from './calls'
import { at, CONFIG, nine } from './samples'

const DAY = 86_400_000
const instant = (offsetMs: number): string => at(offsetMs).replace(/Z$/, '.000Z')
const NOW = instant(0)
const refuse = (code: string, status: number): never => {
  throw { code, status }
}
const missing = (): never => refuse('not_found', 404)

const sources = (a: SourceAccess = {}): Required<SourceAccess> => ({ all: a.all ?? false, source_tags: [...(a.source_tags ?? [])].sort(), accounts: [...(a.accounts ?? [])].sort() })
const models = (a: ModelAccess = {}): Required<ModelAccess> => ({ all: a.all ?? false, models: [...(a.models ?? [])].sort() })
const orNull = <T, R>(v: T | null | undefined, make: (v: T) => R): R | null => (v === null || v === undefined ? null : make(v))

const user = (id: string, username: string, role: TeamUser['role'], rest: Partial<TeamUser> = {}): TeamUser => ({
  id, username, role, status: 'active', must_change_password: false, groups: [], projects: [],
  extra_sources: null, restrict_sources: null, extra_models: null, restrict_models: null,
  created_at: instant(-60 * DAY), updated_at: instant(-10 * DAY), ...rest,
})
const project = (name: string, rest: Partial<TeamProject> = {}): TeamProject => ({
  name, origin: 'store', is_personal: false, policy: null, deadline: null, models: null, accounts: null,
  max_concurrency: null, queue_limit: null, queue_wait_s: null, members: [], created_at: instant(-40 * DAY), updated_at: instant(-5 * DAY), ...rest,
})
const key = (id: string, name: string, owner_id: string, rest: Partial<TeamKey> = {}): TeamKey => ({
  id, prefix: `gwk_${id.slice(-8).padStart(8, '0')}`, name, owner_id, owner_username: '', parent_id: null, origin: 'store',
  bound_project: null, projects: [], no_project: rest.bound_project ? null : 'reject', model_access: null, source_access: null, allowed_cidrs: [],
  status: 'active', created_at: instant(-30 * DAY), updated_at: instant(-30 * DAY), expires_at: null, archived_at: null, ...rest,
})

export const ADMIN_ID = 'usr_dev'
export const MEMBER_ID = 'usr_lin'
export const SOURCE_TAGS: Record<string, string[]> = { 'glm-main': ['cn', 'shared'], 'glm-spare': ['cn', 'shared'], 'minimax-a': ['cn'], 'deepseek-b': ['shared'], 'codex-a': ['codex'], 'custom-a': ['relay'] }

const USERS = (): TeamUser[] => [
  user(ADMIN_ID, 'admin', 'admin'),
  user(MEMBER_ID, 'lin', 'member', { extra_sources: sources({ accounts: ['custom-a'] }) }),
  user('usr_wei', 'wei', 'member', { must_change_password: true }),
  user('usr_old', 'former', 'member', { status: 'disabled' }),
]
type StoredGroup = Omit<TeamGroup, 'members'> & { members: string[] }
const GROUPS = (): StoredGroup[] => [
  { name: 'lab', description: '实验组', source_access: sources({ source_tags: ['cn', 'shared'] }), model_access: models({ all: true }), members: [MEMBER_ID, 'usr_wei'], created_at: instant(-50 * DAY), updated_at: instant(-3 * DAY) },
  { name: 'relay-only', description: '', source_access: sources({ accounts: ['custom-a'] }), model_access: models({ models: ['claude-sonnet-5-5'] }), members: [], created_at: instant(-20 * DAY), updated_at: instant(-20 * DAY) },
]
const member = (user_id: string) => ({ user_id, username: '', granted_at: instant(-9 * DAY) })
const PROJECTS = (): TeamProject[] => [
  project('beta', { policy: 'online', max_concurrency: 8, members: [member(MEMBER_ID), member('usr_wei')] }),
  project('lab/eval', { models: ['deepseek-v4-pro', 'glm-5.3'], deadline: '6h0m0s', members: [member(MEMBER_ID)] }),
]
const KEYS = (): TeamKey[] => [
  key('key_lin_main', 'workstation', MEMBER_ID, { projects: ['beta', 'lab/eval'], no_project: 'personal' }),
  key('key_lin_ci', 'nightly', MEMBER_ID, { parent_id: 'key_lin_main', bound_project: 'beta', model_access: models({ models: ['glm-5.3'] }), source_access: sources({ source_tags: ['cn'] }), created_at: instant(-12 * DAY) }),
  key('key_lin_exp', 'demo', MEMBER_ID, { bound_project: 'lab/eval', status: 'expired', expires_at: instant(-2 * DAY), created_at: instant(-25 * DAY) }),
  key('key_lin_old', 'laptop', MEMBER_ID, { projects: ['beta'], status: 'disabled', archived_at: instant(-7 * DAY), created_at: instant(-55 * DAY) }),
  key('key_adm_ops', 'ops', ADMIN_ID, { bound_project: 'beta', created_at: instant(-15 * DAY) }),
]

const OWN_CALLS = { sample: 'team-b', key: 'key_lin_main' }

type Issue = { name: string } & KeyAccessFields
type Access = Pick<TeamKey, 'bound_project' | 'projects' | 'no_project' | 'model_access' | 'source_access' | 'allowed_cidrs' | 'expires_at'>
const NO_ACCESS: Access = { bound_project: null, projects: [], no_project: null, model_access: null, source_access: null, allowed_cidrs: [], expires_at: null }

function settle(old: Access, body: KeyAccessFields): Access {
  const next: Access = { ...old }
  if (body.bound_project !== undefined) next.bound_project = body.bound_project
  if (body.projects !== undefined) next.projects = [...(body.projects ?? [])].sort()
  if (body.no_project !== undefined) next.no_project = body.no_project
  if (body.model_access !== undefined) next.model_access = orNull(body.model_access, models)
  if (body.source_access !== undefined) next.source_access = orNull(body.source_access, sources)
  if (body.allowed_cidrs !== undefined) next.allowed_cidrs = body.allowed_cidrs ?? []
  if (body.expires_at !== undefined) next.expires_at = body.expires_at
  if (next.bound_project !== null && (next.projects.length > 0 || next.no_project !== null)) refuse('bad_request', 400)
  if (next.bound_project === null) next.no_project ??= 'reject'
  if (next.expires_at !== null && next.expires_at !== old.expires_at && next.expires_at <= NOW) refuse('bad_request', 400)
  return next
}

const within = (inner: readonly string[], outer: readonly string[]): boolean => inner.every((v) => outer.includes(v))
const limitedTo = <T extends { all?: boolean }>(outer: T | null, inner: T | null, inside: (inner: T, outer: T) => boolean): boolean => outer === null || outer.all === true || (inner !== null && inner.all !== true && inside(inner, outer))
const sameOrLess = (outer: Access, inner: Access): boolean =>
  limitedTo(outer.model_access, inner.model_access, (i, o) => within(i.models ?? [], o.models ?? [])) && limitedTo(outer.source_access, inner.source_access, (i, o) => within(i.source_tags ?? [], o.source_tags ?? []) && within(i.accounts ?? [], o.accounts ?? []))

export type TeamRoutes = Pick<
  AdminApi,
  | 'teamUsers' | 'teamUser' | 'createUser' | 'changeUserRole' | 'resetUserPassword' | 'enableUser' | 'disableUser' | 'changeUserAccess'
  | 'teamGroups' | 'teamGroup' | 'createGroup' | 'updateGroup' | 'deleteGroup'
  | 'teamProjects' | 'teamProject' | 'createProject' | 'updateProject' | 'deleteProject' | 'grantProjectMember' | 'revokeProjectMember'
  | 'teamKeys' | 'teamKey' | 'createKey' | 'deriveKey' | 'rotateKey' | 'changeKeyAccess' | 'disableKey'
  | 'mySources' | 'myProjects' | 'myProject' | 'myCalls' | 'myCallsStats' | 'myCall'
  | 'myKeys' | 'myKey' | 'createMyKey' | 'deriveMyKey' | 'rotateMyKey' | 'narrowMyKey' | 'disableMyKey'
>

export function teamRoutes(me: string | undefined, pool: () => AccountRow[], book?: PricingBook): TeamRoutes {
  const users = USERS()
  let groups = GROUPS()
  let projects = PROJECTS()
  const keys = KEYS()
  let made = 0
  const self = users.find((u) => u.id === me)?.id ?? MEMBER_ID

  const answer =
    <A extends unknown[], T>(run: (...args: A) => T) =>
    async (...args: A): Promise<T> =>
      structuredClone(run(...args))

  const find = (id: string): TeamUser => users.find((u) => u.id === id) ?? missing()
  const nameOf = (id: string): string => users.find((u) => u.id === id)?.username ?? ''
  const userView = (u: TeamUser): TeamUser => ({
    ...u,
    groups: groups.filter((g) => g.members.includes(u.id)).map((g) => g.name).sort(),
    projects: projects.filter((p) => p.members.some((m) => m.user_id === u.id)).map((p) => p.name).sort(),
  })
  const changeUser = (id: string, patch: Partial<TeamUser>): TeamUser => userView(Object.assign(find(id), patch, { updated_at: NOW }))
  const lastAdmin = (u: TeamUser): boolean => u.role === 'admin' && u.status === 'active' && users.filter((x) => x.role === 'admin' && x.status === 'active').length === 1
  const password = (p: string): void => void (p.length >= 8 && p.length <= 128 ? undefined : refuse('bad_request', 400))

  const group = (name: string): StoredGroup => groups.find((g) => g.name === name) ?? missing()
  const groupView = (g: StoredGroup): TeamGroup => ({ ...g, members: [...g.members].sort().map((id) => ({ user_id: id, username: nameOf(id) })) })

  const configProjects: TeamProject[] = (CONFIG.projects ?? []).map((p) =>
    project(p.name, { origin: 'config', policy: p.policy, deadline: p.deadline, max_concurrency: p.max_concurrency, queue_limit: p.queue_limit, queue_wait_s: p.queue_wait_s, created_at: null, updated_at: null }),
  )
  const personal = (): TeamProject[] => users.map((u) => project(`~${u.username}`, { is_personal: true, created_at: u.created_at, updated_at: u.created_at }))
  const allProjects = (): TeamProject[] => [...configProjects, ...projects, ...personal()].sort((a, b) => (a.name < b.name ? -1 : 1)).map((p) => ({ ...p, members: p.members.map((m) => ({ ...m, username: nameOf(m.user_id) })) }))
  const stored = (name: string): TeamProject => projects.find((p) => p.name === name) ?? (allProjects().some((p) => p.name === name) ? refuse('config_read_only', 409) : missing())
  const sharedProject = (name: string): TeamProject => {
    const found = projects.find((p) => p.name === name) ?? configProjects.find((p) => p.name === name)
    if (found) return found
    return personal().some((p) => p.name === name) ? refuse('bad_request', 400) : missing()
  }
  const projectView = (name: string): TeamProject => allProjects().find((p) => p.name === name) ?? missing()
  const mayUse = (owner: string): string[] => allProjects().filter((p) => p.members.some((m) => m.user_id === owner) || p.name === `~${nameOf(owner)}`).map((p) => p.name)

  const keyView = (k: TeamKey): TeamKey => ({ ...k, owner_username: nameOf(k.owner_id) })
  const listed = (all: boolean | undefined, owner?: string): TeamKey[] => keys.filter((k) => (all || k.status !== 'disabled') && (owner === undefined || k.owner_id === owner)).sort((a, b) => (a.created_at < b.created_at ? 1 : -1))
  const keyOf = (id: string, owner?: string): TeamKey => keys.find((k) => k.id === id && (owner === undefined || k.owner_id === owner)) ?? missing()
  const activeKey = (id: string, owner?: string): TeamKey => {
    const k = keyOf(id, owner)
    return k.status === 'disabled' ? refuse('key_not_active', 409) : k
  }
  const scoped = (owner: string, a: Access, parent: Access | null): void => {
    const named = a.bound_project === null ? a.projects : [a.bound_project]
    if (!within(named, mayUse(owner))) refuse('invalid_scope', 400)
    if (!parent) return
    const outer = parent.bound_project === null ? [...parent.projects, ...(parent.no_project === 'personal' ? [`~${nameOf(owner)}`] : [])] : [parent.bound_project]
    if (!within(named, outer) || !sameOrLess(parent, { ...a, model_access: a.model_access ?? parent.model_access, source_access: a.source_access ?? parent.source_access })) refuse('invalid_scope', 400)
  }
  const plaintext = (k: TeamKey): string => `${k.prefix}_example-only-not-a-real-key_${made}`
  const issue = (owner: string, body: Issue, parent: TeamKey | null): IssuedKey => {
    if (find(owner).status !== 'active') missing()
    const access = settle(NO_ACCESS, body)
    scoped(owner, access, parent)
    const n = String(++made).padStart(4, '0')
    const k = key(`key_dev_${n}`, body.name, owner, { ...access, parent_id: parent?.id ?? null, created_at: NOW, updated_at: NOW })
    keys.push(k)
    return { key: plaintext(k), item: keyView(k) }
  }
  const derive = (body: Issue & { parent_id: string }, owner?: string): IssuedKey => {
    const parent = keyOf(body.parent_id, owner)
    if (parent.parent_id !== null) refuse('key_depth_exceeded', 400)
    if (parent.status !== 'active') refuse('key_not_active', 409)
    return issue(parent.owner_id, body, parent)
  }
  const rotate = (id: string, owner?: string): IssuedKey => {
    const k = activeKey(id, owner)
    Object.assign(k, { prefix: `gwk_r${String(++made).padStart(7, '0')}`, updated_at: NOW })
    return { key: plaintext(k), item: keyView(k) }
  }
  const access = (body: KeyAccessFields & { id: string }, owner?: string): TeamKey => {
    const k = activeKey(body.id, owner)
    const next = settle(k, body)
    if ((next.bound_project === null) !== (k.bound_project === null)) refuse('bad_request', 400)
    scoped(k.owner_id, next, k.parent_id === null ? null : keyOf(k.parent_id))
    if (owner !== undefined) {
      const wider = next.bound_project !== k.bound_project || !within(next.projects, k.projects) || (next.no_project !== k.no_project && next.no_project !== 'reject') || (k.expires_at !== null && (next.expires_at === null || next.expires_at > k.expires_at))
      if (wider || !sameOrLess(k, next)) refuse('invalid_scope', 400)
    }
    const expired = next.expires_at !== null && next.expires_at <= NOW
    return keyView(Object.assign(k, next, { status: expired ? 'expired' : 'active', updated_at: NOW }))
  }
  const disable = (id: string, owner?: string) => {
    keyOf(id, owner)
    for (const k of keys) if ((k.id === id || k.parent_id === id) && k.status !== 'disabled') Object.assign(k, { status: 'disabled', archived_at: NOW, updated_at: NOW })
    return { id, result: 'disabled' as const }
  }
  const mine = (k: TeamKey): MyKeyDetail => {
    const { prefix: _prefix, owner_username: _owner, updated_at: _updated, ...rest } = k
    return { ...rest, has_revoked_entries: k.id === 'key_lin_old' }
  }
  const mineIssued = ({ key: secret, item }: IssuedKey): IssuedMyKey => ({ key: secret, item: mine(item) })

  const granted = (): { all: boolean; tags: string[]; accounts: string[] } => {
    const u = find(self)
    const from = [...groups.filter((g) => g.members.includes(self)).map((g) => g.source_access), ...(u.extra_sources ? [u.extra_sources] : [])]
    return { all: u.role === 'admin' || from.some((a) => a.all), tags: from.flatMap((a) => a.source_tags ?? []), accounts: from.flatMap((a) => a.accounts ?? []) }
  }
  const mySources = (): MySource[] => {
    const g = granted()
    return pool().flatMap((a): MySource[] => {
      const matched = a.source_tags.filter((tag) => g.all || g.tags.includes(tag))
      if (!g.all && matched.length === 0 && !g.accounts.includes(a.id)) return []
      return [{ id: a.id, preset: a.preset, matched_source_tags: matched, models: a.models, state: a.state, scoped_callable: a.callable, cooldown_until: a.cooldown_until, model_cooldowns: a.model_cooldowns.flatMap(({ model, until }) => (until === null ? [] : [{ model, until }])), breaker_state: a.breaker.state, admission: a.admission }]
    })
  }
  const sees = (account: string | null): string | null => (account !== null && mySources().some((s) => s.id === account) ? account : null)
  const myProject = (p: TeamProject): MyProject => ({
    name: p.name, is_personal: p.is_personal, origin: p.origin, policy: p.policy, deadline: p.deadline, max_concurrency: p.max_concurrency, queue_limit: p.queue_limit, queue_wait_s: p.queue_wait_s, models: p.models,
    own_summary: {
      from: nine(-7 * DAY),
      to: nine(0),
      ...(p.name === 'beta' ? { calls: 41, recovered: 4, not_recovered: 3, usage: { input_tokens: { value: 182_000, unit: 'token', source: 'measured' as const } } } : { calls: 0, recovered: 0, not_recovered: 0, usage: {} }),
      ...(book ? { list_cost_micros: p.name === 'beta' ? 1_230_000 : null, list_unpriced_calls: p.name === 'beta' ? 2 : 0, cost_missing_calls: p.name === 'beta' ? 1 : 0 } : { list_cost_micros: null, list_unpriced_calls: null, cost_missing_calls: null }),
      ...(book?.rates ?? PRICING_OFF),
    },
  })
  const myProjects = (): MyProject[] => {
    const names = new Set(mayUse(self))
    return allProjects().filter((p) => names.has(p.name)).map(myProject)
  }

  const own: RowView = { keep: (r) => r.key_id === OWN_CALLS.sample, decorate: (r) => ({ ...r, key_id: OWN_CALLS.key }) }
  const asked = <Q extends { key_id?: string }>(q: Q): Q => (q.key_id === undefined ? q : { ...q, key_id: q.key_id === OWN_CALLS.key ? OWN_CALLS.sample : q.key_id })
  const myRow = (r: CallRow): MyCallRow => {
    const { events: _events, attempt_path: _path, cost_micros: _cost, failed_cost_micros: _failed, blocked_cost_micros: _blocked, pricing_status: _status, ...rest } = r
    return { ...rest, account: sees(r.account) }
  }
  const myBuckets = (buckets: StatsBucket[]): MyCallsStatsAnswer['buckets'] => buckets.map(({ cost_micros: _cost, ...rest }) => rest)
  const myMetrics = <M extends Partial<StatsMetrics>>({ cost_micros: _cost, failed_cost_micros: _failed, blocked_cost_micros: _blocked, unpriced_calls: _unpriced, ...rest }: M) => rest
  const myCall = (ref: string): MyCallDetail => {
    const d = callAnswer(ref, own, book)
    if (d.key_id !== OWN_CALLS.key || callsAnswer({ call_id: d.id, period: 'all' }, own).total + callsAnswer({ call_id: d.id, segment: 'running' }, own).total === 0) refuse('call_not_found', 404)
    const { message: _m, upstream_error_body: _u, skips: _s, omitted_skips: _o, summaries: _y, events: _e, attempt_path: _p, cost_micros: _c, failed_cost_micros: _f, blocked_cost_micros: _b, pricing_status: _t, price_version: _v, attempt_records, waits, sent_headers: _h, ...rest } = d
    return {
      ...rest,
      sent_headers: d.ended_at === null ? null : { 'X-Godwit-Call-Id': d.id },
      account: sees(d.account),
      attempt_records: attempt_records?.map(({ adapter: _adapter, request_id: _request, error: _error, cost_micros: _cost, price_source: _source, ...a }) => ({ ...a, account: sees(a.account) })) ?? null,
      waits: waits?.map((w) => ({ ...w, account: sees(w.account) })) ?? null,
    }
  }

  return {
    teamUsers: answer(() => ({ users: users.map(userView) })),
    teamUser: answer((id: string) => userView(find(id))),
    createUser: answer((body) => {
      if (body.username === '') refuse('bad_request', 400)
      password(body.password)
      if (users.some((u) => u.username.toLowerCase() === body.username.toLowerCase())) refuse('name_conflict', 409)
      const u = user(`usr_new${++made}`, body.username, body.role, { must_change_password: true, created_at: NOW, updated_at: NOW })
      users.push(u)
      return userView(u)
    }),
    changeUserRole: answer((body) => (body.role === 'member' && lastAdmin(find(body.id)) ? refuse('last_admin_protected', 409) : changeUser(body.id, { role: body.role }))),
    resetUserPassword: answer((body) => (password(body.password), changeUser(body.id, { must_change_password: true }))),
    enableUser: answer((body) => (password(body.password), find(body.id).status === 'active' ? refuse('user_not_disabled', 409) : changeUser(body.id, { status: 'active', must_change_password: true }))),
    disableUser: answer((body) => {
      if (lastAdmin(find(body.id))) refuse('last_admin_protected', 409)
      for (const k of keys) if (k.owner_id === body.id && k.status !== 'disabled') Object.assign(k, { status: 'disabled', archived_at: NOW, updated_at: NOW })
      return changeUser(body.id, { status: 'disabled' })
    }),
    changeUserAccess: answer(({ id, ...body }) => {
      const patch: Partial<TeamUser> = {}
      if (body.extra_sources !== undefined) patch.extra_sources = orNull(body.extra_sources, sources)
      if (body.restrict_sources !== undefined) patch.restrict_sources = orNull(body.restrict_sources, sources)
      if (body.extra_models !== undefined) patch.extra_models = orNull(body.extra_models, models)
      if (body.restrict_models !== undefined) patch.restrict_models = orNull(body.restrict_models, models)
      return changeUser(id, patch)
    }),

    teamGroups: answer(() => ({ groups: [...groups].sort((a, b) => (a.name < b.name ? -1 : 1)).map(groupView) })),
    teamGroup: answer((name: string) => groupView(group(name))),
    createGroup: answer((body) => {
      if (groups.some((g) => g.name === body.name)) refuse('name_conflict', 409)
      const g: StoredGroup = { name: body.name, description: body.description ?? '', source_access: sources(body.source_access), model_access: models(body.model_access), members: (body.members ?? []).map((id) => find(id).id), created_at: NOW, updated_at: NOW }
      groups.push(g)
      return groupView(g)
    }),
    updateGroup: answer((body) => {
      const g = group(body.name)
      const name = body.new_name ?? g.name
      if (name !== g.name && groups.some((x) => x.name === name)) refuse('name_conflict', 409)
      return groupView(
        Object.assign(g, {
          name,
          description: body.description ?? g.description,
          source_access: body.source_access ? sources(body.source_access) : g.source_access,
          model_access: body.model_access ? models(body.model_access) : g.model_access,
          members: body.members?.map((id) => find(id).id) ?? g.members,
          updated_at: NOW,
        }),
      )
    }),
    deleteGroup: answer(({ name }) => {
      group(name)
      groups = groups.filter((g) => g.name !== name)
      return { name, result: 'deleted' as const }
    }),

    teamProjects: answer(() => ({ projects: allProjects() })),
    teamProject: answer(projectView),
    createProject: answer((body) => {
      if (body.name.startsWith('~')) refuse('bad_request', 400)
      if (allProjects().some((p) => p.name === body.name)) refuse('name_conflict', 409)
      projects.push(project(body.name, { ...body, created_at: NOW, updated_at: NOW }))
      return projectView(body.name)
    }),
    updateProject: answer((body) => {
      Object.assign(stored(body.name), body, { updated_at: NOW })
      return projectView(body.name)
    }),
    deleteProject: answer(({ name }) => {
      stored(name)
      projects = projects.filter((p) => p.name !== name)
      return { name, result: 'deleted' as const }
    }),
    grantProjectMember: answer(({ user_id, project: name }) => {
      const p = sharedProject(name)
      if (!p.members.some((m) => m.user_id === find(user_id).id)) p.members.push({ user_id, username: '', granted_at: NOW })
      return { user_id, project: name, result: 'granted' as const }
    }),
    revokeProjectMember: answer(({ user_id, project: name }) => {
      const p = sharedProject(name)
      if (!p.members.some((m) => m.user_id === user_id)) missing()
      p.members = p.members.filter((m) => m.user_id !== user_id)
      return { user_id, project: name, result: 'revoked' as const }
    }),

    teamKeys: answer((q) => ({ keys: listed(q.include_archived, q.owner || undefined).map(keyView) })),
    teamKey: answer((id: string) => keyView(keyOf(id))),
    createKey: answer((body) => issue(body.owner_id, body, null)),
    deriveKey: answer((body) => derive(body)),
    rotateKey: answer(({ id }) => rotate(id)),
    changeKeyAccess: answer((body) => access(body)),
    disableKey: answer(({ id }) => disable(id)),

    mySources: answer(() => {
      const list = mySources()
      return { snapshot_at: nine(0), summary: { total: list.length, scoped_callable: list.filter((s) => s.scoped_callable).length }, sources: list }
    }),
    myProjects: answer(() => ({ projects: myProjects() })),
    myProject: answer((name: string) => myProjects().find((p) => p.name === name) ?? missing()),
    myCalls: answer((q) => {
      const { rows, ...rest } = callsAnswer(asked(q), own, book)
      return { ...rest, rows: rows.map(myRow) }
    }),
    myCallsStats: answer((q) => {
      const { total, groups, buckets, ...rest } = statsAnswer(asked(q), own, book)
      const mineOf = (g: StatsGroup) => ({ ...myMetrics(g), key: q.dimension === 'key_id' && g.key === OWN_CALLS.sample ? OWN_CALLS.key : g.key, buckets: myBuckets(g.buckets) })
      return { ...rest, total: myMetrics(total), ...(groups ? { groups: groups.map(mineOf) } : {}), buckets: myBuckets(buckets) }
    }),
    myCall: answer(myCall),
    myKeys: answer((q) => ({ keys: listed(q.include_archived, self).map(mine) })),
    myKey: answer((id: string) => mine(keyOf(id, self))),
    createMyKey: answer((body) => mineIssued(issue(self, body, null))),
    deriveMyKey: answer((body) => mineIssued(derive(body, self))),
    rotateMyKey: answer(({ id }) => mineIssued(rotate(id, self))),
    narrowMyKey: answer((body) => mine(access(body, self))),
    disableMyKey: answer(({ id }) => disable(id, self)),
  }
}

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { createElement, type ReactNode } from 'react'
import { afterEach, describe, expect, test } from 'vitest'
import { MEMBER_CAPABILITIES, TEAM_ADMIN_CAPABILITIES } from '../mock/contract/samples'
import { createWorld } from '../mock/contract/world'
import * as actions from './actions'
import { MY_CALLS_KEYS, MY_STATS_KEYS, myCallsQueryString, myKeysQueryString, myStatsQueryString, teamKeysQueryString, type AdminApi, type MyCallsQuery, type MyStatsQuery } from './api'
import { injectBackend, type Backend } from './backend'
import { CapabilitiesOverrideContext } from './capabilities-context'
import { isMemberActor, SINGLE_ADMIN_CAPABILITIES, type Capabilities } from './contract'
import { backend as fake } from './fake'
import * as hooks from './hooks'
import { ensureSession, syncCapabilities } from './session'
import { planWrite, type TeamWriteKind } from './views/writes'

afterEach(() => {
  cleanup()
  injectBackend(null)
})

describe('the query strings of the team and of a member', () => {
  /** The query parameters the contract declares for one GET route, read from its text. */
  function declared(path: string): string[] {
    const yaml = readFileSync(join(process.cwd(), '..', 'api/admin/openapi.yaml'), 'utf8')
    const from = yaml.indexOf(`\n  ${path}:\n`) + 1
    const block = yaml.slice(from, yaml.indexOf('\n      responses:', from))
    return [...block.matchAll(/^ {6}- (?:in: query\n {8})?(?:name: (\w+)|\{name: (\w+), in: query|\$ref: '#\/components\/parameters\/(\w+)')/gm)].map((m) => m[1] ?? m[2] ?? m[3])
  }

  test('the member lists allow exactly what the contract declares', () => {
    expect([...MY_CALLS_KEYS].sort()).toEqual(declared('/admin/v1/my/calls').sort())
    expect([...MY_STATS_KEYS].sort()).toEqual(declared('/admin/v1/my/calls/stats').sort())
  })

  test('what only an administrator may ask never goes out', () => {
    const extra = { while_full: true, account: 'a', adapter: 'codex', event: 'none', event_impact: 'absorbed', skip_reason: 'cooling', nonsense: 1 }
    expect(myCallsQueryString({ ...extra, project: 'beta' } as MyCallsQuery)).toBe('project=beta')
    expect(myStatsQueryString({ ...extra, dimension: 'model' } as MyStatsQuery)).toBe('dimension=model')
    for (const dimension of ['account', 'adapter']) expect(() => myStatsQueryString({ dimension } as unknown as MyStatsQuery)).toThrow(expect.objectContaining({ code: 'bad_request', local: true }))
  })

  test.each<[string, () => string]>([
    ['a period beside a span', () => myCallsQueryString({ period: '7d', start_time: '2030-01-01T00:00:00Z' })],
    ['a code beside code_missing', () => myCallsQueryString({ code: 'x', code_missing: true })],
    ['a sort by usage without a measure', () => myCallsQueryString({ sort_by: 'usage' })],
    ['a measure without that sort', () => myCallsQueryString({ measure: 'input_tokens' })],
    ['a window for the calls in flight', () => myCallsQueryString({ segment: 'running', period: '7d' })],
    ['a phase of finished calls', () => myCallsQueryString({ phase: 'waiting' })],
    ['a page of none', () => myCallsQueryString({ limit: 0 })],
    ['a page of too many', () => myCallsQueryString({ limit: 501 })],
    ['a negative offset', () => myCallsQueryString({ offset: -1 })],
    ['statistics of calls in flight', () => myStatsQueryString({ segment: 'running' } as unknown as MyStatsQuery)],
    ['statistics with a period beside a span', () => myStatsQueryString({ period: '7d', end_time: '2030-01-01T00:00:00Z' })],
  ])('%s is refused here', (_what, make) => {
    expect(make).toThrow(expect.objectContaining({ code: 'bad_request', status: 0 }))
  })

  test('the key lists send what narrows them, and nothing else', () => {
    expect(teamKeysQueryString({})).toBe('')
    expect(teamKeysQueryString({ owner: '', include_archived: false })).toBe('')
    expect(teamKeysQueryString(Object.assign({ owner: 'usr a', include_archived: true }, { status: 'active' }))).toBe('include_archived=true&owner=usr%20a')
    expect(myKeysQueryString(Object.assign({ include_archived: true }, { owner: 'someone' }))).toBe('include_archived=true')
  })
})

test('a member is told by the role of the actor alone', () => {
  expect(isMemberActor(MEMBER_CAPABILITIES)).toBe(true)
  expect(isMemberActor(TEAM_ADMIN_CAPABILITIES)).toBe(false)
  expect(isMemberActor(SINGLE_ADMIN_CAPABILITIES)).toBe(false)
  expect(isMemberActor(null)).toBe(false)
})

/** Every read hook of the console, run at once over a backend that counts. */
const TEAM_READS = {
  teamUsers: () => hooks.useTeamUsers(),
  teamUser: () => hooks.useTeamUser('usr_lin'),
  teamGroups: () => hooks.useTeamGroups(),
  teamGroup: () => hooks.useTeamGroup('lab'),
  teamProjects: () => hooks.useTeamProjects(),
  teamProject: () => hooks.useTeamProject('beta'),
  teamKeys: () => hooks.useTeamKeys({ include_archived: true }),
  teamKey: () => hooks.useTeamKey('key_lin_main'),
}
const ADMIN_READS = {
  ...TEAM_READS,
  status: () => hooks.useStatus(),
  config: () => hooks.useConfig(),
  plugins: () => hooks.usePlugins(),
  accounts: () => hooks.useAccounts(),
  account: () => hooks.useAccount('new'),
  presets: () => hooks.usePresets(),
  calls: () => hooks.useCallList({}),
  callsStats: () => hooks.useCallsStats({}),
  call: () => hooks.useCallDetail('100000', undefined),
  events: () => hooks.useEvents({}),
}
const MY_READS = {
  mySources: () => hooks.useMySources(),
  myProjects: () => hooks.useMyProjects(),
  myProject: () => hooks.useMyProject('beta'),
  myCalls: () => hooks.useMyCalls({}),
  myCallsStats: () => hooks.useMyCallsStats({}),
  myCall: () => hooks.useMyCall('100003', undefined),
  myKeys: () => hooks.useMyKeys(),
  myKey: () => hooks.useMyKey('key_lin_main'),
}

async function openHooks<T>(caps: Capabilities, use: () => T, over: Partial<AdminApi> = {}) {
  const asked: string[] = []
  const world: AdminApi = { ...createWorld({ me: caps.actor?.id }), ...over }
  const counted = Object.fromEntries(Object.entries(world).map(([name, f]) => [name, (...args: unknown[]) => (asked.push(name), (f as (...a: unknown[]) => unknown)(...args))]))
  injectBackend({ ...fake, ...counted, probeSession: async () => caps, confirmSession: async () => caps } as Backend)
  await ensureSession('/')
  syncCapabilities(caps)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, createElement(CapabilitiesOverrideContext.Provider, { value: caps }, children))
  const view = renderHook(use, { wrapper })
  return { ...view, asked, client }
}
const all = (reads: Record<string, () => { data?: unknown }>) => () => Object.fromEntries(Object.entries(reads).map(([name, use]) => [name, use()]))
const settled = async (run: () => void) => {
  await waitFor(run)
  await act(() => new Promise((done) => setTimeout(done, 20)))
}

describe('who may read what', () => {
  test('a member asks only for their own: none of the administrator’s routes', async () => {
    const { result, asked } = await openHooks(MEMBER_CAPABILITIES, all({ ...ADMIN_READS, ...MY_READS }))
    await settled(() => expect(Object.keys(MY_READS).filter((name) => result.current[name]?.data === undefined)).toEqual([]))
    expect([...new Set(asked)].sort()).toEqual(Object.keys(MY_READS).sort())
    for (const name of Object.keys(ADMIN_READS)) expect(result.current[name]?.data, name).toBeUndefined()
  })

  test('an administrator of a team reads all of it, and their own', async () => {
    const { result, asked } = await openHooks(TEAM_ADMIN_CAPABILITIES, all({ ...TEAM_READS, mySources: MY_READS.mySources, myKeys: MY_READS.myKeys }))
    await settled(() => expect(Object.values(result.current).every((q) => q.data !== undefined)).toBe(true))
    expect([...new Set(asked)].sort()).toEqual([...Object.keys(TEAM_READS), 'myKeys', 'mySources'].sort())
  })

  test('with the team off the team is not asked, whatever the permissions say', async () => {
    const { asked } = await openHooks({ ...TEAM_ADMIN_CAPABILITIES, features: { ...TEAM_ADMIN_CAPABILITIES.features, team: false } }, all(TEAM_READS))
    await settled(() => expect(asked).toEqual([]))
  })

  test.each([
    ['team.manage', ['teamUsers', 'teamUser', 'teamGroups', 'teamGroup']],
    ['projects.read_all', ['teamProjects', 'teamProject']],
    ['keys.manage_all', ['teamKeys', 'teamKey']],
    ['sources.read_scoped', ['mySources']],
    ['projects.read_own', ['myProjects', 'myProject']],
    ['calls.read_own', ['myCalls', 'myCallsStats', 'myCall']],
    ['keys.manage_own', ['myKeys', 'myKey']],
  ] as const)('%s opens its own reads alone', async (permission, want) => {
    const { asked } = await openHooks({ ...TEAM_ADMIN_CAPABILITIES, actor: null, permissions: [permission] }, all({ ...TEAM_READS, ...MY_READS }))
    await settled(() => expect([...new Set(asked)].sort()).toEqual([...want].sort()))
  })

  test('without a ledger a member’s calls are not asked for, their keys are', async () => {
    const { asked } = await openHooks({ ...MEMBER_CAPABILITIES, features: { ...MEMBER_CAPABILITIES.features, ledger: false } }, all(MY_READS))
    await settled(() => expect([...new Set(asked)].sort()).toEqual(['myKey', 'myKeys', 'myProject', 'myProjects', 'mySources']))
  })

  test('nothing is asked about a thing without a name', async () => {
    const { asked } = await openHooks(TEAM_ADMIN_CAPABILITIES, () => [hooks.useTeamUser(''), hooks.useTeamGroup(''), hooks.useTeamProject(''), hooks.useTeamKey(''), hooks.useMyProject(''), hooks.useMyKey(''), hooks.useMyCall('', undefined)])
    await settled(() => expect(asked).toEqual([]))
  })

  test('the plain key list and the one that says no archived keys are one answer', async () => {
    const { asked, result } = await openHooks(MEMBER_CAPABILITIES, () => [hooks.useMyKeys(), hooks.useMyKeys({ include_archived: false })])
    await settled(() => expect(result.current.every((q) => q.data !== undefined)).toBe(true))
    expect(asked).toEqual(['myKeys'])
  })
})

describe('a write of the team', () => {
  const kinds: TeamWriteKind[] = ['team_user', 'team_group', 'team_project', 'team_key', 'my_key']
  const names = (kind: TeamWriteKind, error: unknown) => planWrite(kind, 'x', error).refresh.map((k) => k[0])

  test.each(kinds)('%s marks what it can change, for the team and for the member', (kind) => {
    const list = names(kind, null)
    expect(planWrite(kind, 'x', null)).toMatchObject({ cls: 'A', remove: [] })
    expect(list).toEqual(expect.arrayContaining(['team_keys', 'team_key', 'my_keys', 'my_key']))
    if (kind !== 'team_key' && kind !== 'my_key') expect(list).toEqual(expect.arrayContaining(['team_projects', 'team_project', 'my_projects', 'my_project', 'team_users', 'team_user']))
    if (kind === 'team_user' || kind === 'team_group') expect(list).toEqual(expect.arrayContaining(['team_groups', 'team_group', 'my_sources']))
    if (kind === 'team_project' || kind === 'team_key') expect(list).toContain('config')
  })

  test.each(kinds)('%s: a refusal changes nothing, a list that is out of date is read again, and an unknown end too', (kind) => {
    const every = names(kind, null)
    for (const f of [{ code: 'invalid_scope', status: 400 }, { code: 'rate_limited', status: 429 }, { code: 'browser_session_required', status: 403 }, { code: 'auth_busy', status: 503 }]) expect(planWrite(kind, 'x', f), f.code).toEqual({ cls: 'N', refresh: [], remove: [] })
    for (const f of [{ code: 'not_found', status: 404 }, { code: 'name_conflict', status: 409 }]) {
      expect(planWrite(kind, 'x', f).cls, f.code).toBe('N')
      expect(names(kind, f), f.code).toEqual(every)
    }
    for (const f of [{ code: 'network_error', status: 0 }, { code: 'internal_error', status: 500 }, { code: 'http_502', status: 502 }, { code: 'bad_answer', status: 200 }]) {
      expect(planWrite(kind, 'x', f).cls, f.code).toBe('U')
      expect(names(kind, f), f.code).toEqual(every)
    }
  })

  test('the lists on the page are read again, and the plaintext is kept only until it is reset', async () => {
    const { result, asked, client } = await openHooks(MEMBER_CAPABILITIES, () => ({ keys: hooks.useMyKeys(), write: hooks.useTeamWrite('my_key', actions.createMyKey) }))
    await waitFor(() => expect(result.current.keys.data?.keys).toHaveLength(3))
    await act(() => result.current.write[0]({ name: 'new', bound_project: 'beta' }))
    await waitFor(() => expect(result.current.keys.data?.keys).toHaveLength(4))
    expect(asked.filter((name) => name === 'myKeys')).toHaveLength(2)
    expect(result.current.write[1].result?.key).toMatch(/^gwk_/)
    expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain('example-only')
    act(() => result.current.write[2]())
    expect(result.current.write[1].result).toBeNull()
  })

  test('a write on the signed-in user asks again what they may do; one on somebody else does not', async () => {
    const { result, asked } = await openHooks(TEAM_ADMIN_CAPABILITIES, () => hooks.useTeamWrite('team_user', actions.changeUserAccess))
    await act(() => result.current[0]({ id: 'usr_lin', restrict_models: null }))
    expect(asked).toEqual(['changeUserAccess'])
    await act(() => result.current[0]({ id: 'usr_dev', restrict_models: null }))
    await waitFor(() => expect(asked).toEqual(['changeUserAccess', 'changeUserAccess', 'capabilities']))
  })

  test('each write sends its own body, once', async () => {
    const seen: [string, unknown][] = []
    const spy = new Proxy({}, { get: (_t, name) => (name === 'then' ? undefined : async (body: unknown) => void seen.push([String(name), body])), has: () => true })
    injectBackend(spy as Backend)
    const PAIR = { user_id: 'u', project: 'p' }
    const calls: [string, () => Promise<unknown>, unknown][] = [
      ['createUser', () => actions.createUser({ username: 'a', role: 'member', password: 'p' }), { username: 'a', role: 'member', password: 'p' }],
      ['changeUserRole', () => actions.changeUserRole({ id: 'u', role: 'admin' }), { id: 'u', role: 'admin' }],
      ['resetUserPassword', () => actions.resetUserPassword({ id: 'u', password: 'p' }), { id: 'u', password: 'p' }],
      ['enableUser', () => actions.enableUser({ id: 'u', password: 'p' }), { id: 'u', password: 'p' }],
      ['disableUser', () => actions.disableUser('u'), { id: 'u' }],
      ['changeUserAccess', () => actions.changeUserAccess({ id: 'u', extra_models: null }), { id: 'u', extra_models: null }],
      ['createGroup', () => actions.createGroup({ name: 'g' }), { name: 'g' }],
      ['updateGroup', () => actions.updateGroup({ name: 'g', description: '' }), { name: 'g', description: '' }],
      ['deleteGroup', () => actions.deleteGroup('g'), { name: 'g' }],
      ['createProject', () => actions.createProject({ name: 'p' }), { name: 'p' }],
      ['updateProject', () => actions.updateProject({ name: 'p', policy: null }), { name: 'p', policy: null }],
      ['deleteProject', () => actions.deleteProject('p'), { name: 'p' }],
      ['grantProjectMember', () => actions.grantProjectMember(PAIR), PAIR],
      ['revokeProjectMember', () => actions.revokeProjectMember(PAIR), PAIR],
      ['createKey', () => actions.createKey({ owner_id: 'u', name: 'k' }), { owner_id: 'u', name: 'k' }],
      ['deriveKey', () => actions.deriveKey({ parent_id: 'k', name: 'c' }), { parent_id: 'k', name: 'c' }],
      ['rotateKey', () => actions.rotateKey('k'), { id: 'k' }],
      ['changeKeyAccess', () => actions.changeKeyAccess({ id: 'k', projects: [] }), { id: 'k', projects: [] }],
      ['disableKey', () => actions.disableKey('k'), { id: 'k' }],
      ['createMyKey', () => actions.createMyKey({ name: 'k' }), { name: 'k' }],
      ['deriveMyKey', () => actions.deriveMyKey({ parent_id: 'k', name: 'c' }), { parent_id: 'k', name: 'c' }],
      ['rotateMyKey', () => actions.rotateMyKey('k'), { id: 'k' }],
      ['narrowMyKey', () => actions.narrowMyKey({ id: 'k', projects: [] }), { id: 'k', projects: [] }],
      ['disableMyKey', () => actions.disableMyKey('k'), { id: 'k' }],
      ['myCall', () => actions.readMyCall('1@p'), '1@p'],
    ]
    for (const [, call] of calls) await call()
    expect(seen).toEqual(calls.map(([name, , body]) => [name, body]))
  })
})

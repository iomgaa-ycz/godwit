// @vitest-environment node
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { QueryClient } from '@tanstack/react-query'
import { afterEach, describe, expect, test, vi } from 'vitest'
import type { components } from '../api/generated/openapi'
import { CAPABILITIES, CONFIG, PLUGINS, PRESETS } from '../mock/contract/samples'
import { EVENT_IDS, eventDetail, eventsAnswer } from '../mock/contract/events'
import { MEMBER_ID } from '../mock/contract/team'
import { createWorld } from '../mock/contract/world'
import { fetchPricing } from './api'
import { backend, routes, routeTable } from './http'
import { planWrite } from './views/writes'

type Method = 'GET' | 'POST'

interface Operation {
  id: string
  method: string
  path: string
  browserOnly: boolean
}

function parseOperations(text: string): Operation[] {
  const ops: Operation[] = []
  let path = ''
  let op: Operation | null = null
  for (const line of text.split('\n')) {
    const p = /^ {2}(\/\S+):\s*$/.exec(line)
    if (p) {
      path = p[1]
      op = null
      continue
    }
    if (/^\S/.test(line)) {
      path = ''
      op = null
      continue
    }
    const m = /^ {4}(get|post|put|delete|patch):\s*$/.exec(line)
    if (m && path) {
      op = { id: '', method: m[1].toUpperCase(), path, browserOnly: false }
      ops.push(op)
      continue
    }
    if (!op || !/^ {6}\S/.test(line)) continue
    const id = /^ {6}operationId:\s*(\S+)/.exec(line)
    if (id) op.id = id[1]
    if (/^ {6}x-browser-only:\s*true\s*$/.test(line)) op.browserOnly = true
  }
  return ops
}

const ORDINARY_ROUTES: Record<string, [Method, string]> = {
  accounts: ['GET', '/admin/v1/accounts'],
  counters: ['GET', '/admin/v1/counters'],
  presets: ['GET', '/admin/v1/presets'],
  pricing: ['GET', '/admin/v1/pricing'],
  clear_cooldown: ['POST', '/admin/v1/accounts/clear-cooldown'],
  reset_breaker: ['POST', '/admin/v1/accounts/reset-breaker'],
  restore: ['POST', '/admin/v1/accounts/restore'],
  refresh_models: ['POST', '/admin/v1/accounts/refresh-models'],
  reload: ['POST', '/admin/v1/reload'],
  create_account: ['POST', '/admin/v1/accounts/create'],
  update_account: ['POST', '/admin/v1/accounts/update'],
  delete_account: ['POST', '/admin/v1/accounts/delete'],
  codex_login_start: ['POST', '/admin/v1/codex/login/start'],
  codex_login_relogin: ['POST', '/admin/v1/codex/login/relogin'],
  codex_login_status: ['POST', '/admin/v1/codex/login/status'],
  codex_login_cancel: ['POST', '/admin/v1/codex/login/cancel'],
  status: ['GET', '/admin/v1/status'],
  config: ['GET', '/admin/v1/config'],
  plugins: ['GET', '/admin/v1/plugins'],
  capabilities: ['GET', '/admin/v1/capabilities'],
  account: ['GET', '/admin/v1/accounts/{id}'],
  calls: ['GET', '/admin/v1/calls'],
  calls_stats: ['GET', '/admin/v1/calls/stats'],
  call_detail: ['GET', '/admin/v1/calls/{id}'],
  events: ['GET', '/admin/v1/events'],
  event_detail: ['GET', '/admin/v1/events/{id}'],
  my_tokens: ['GET', '/admin/v1/my/tokens'],
  revoke_my_token: ['POST', '/admin/v1/my/tokens/revoke'],
  my_sources: ['GET', '/admin/v1/my/sources'],
  my_projects: ['GET', '/admin/v1/my/projects'],
  my_project: ['GET', '/admin/v1/my/projects/{name}'],
  my_calls: ['GET', '/admin/v1/my/calls'],
  my_calls_stats: ['GET', '/admin/v1/my/calls/stats'],
  my_call: ['GET', '/admin/v1/my/calls/{id}'],
  my_keys: ['GET', '/admin/v1/my/keys'],
  my_key: ['GET', '/admin/v1/my/keys/{id}'],
  disable_my_key: ['POST', '/admin/v1/my/keys/disable'],
  team_users: ['GET', '/admin/v1/users'],
  team_user: ['GET', '/admin/v1/users/{id}'],
  disable_user: ['POST', '/admin/v1/users/disable'],
  change_user_access: ['POST', '/admin/v1/users/access'],
  team_groups: ['GET', '/admin/v1/groups'],
  team_group: ['GET', '/admin/v1/groups/{name}'],
  create_group: ['POST', '/admin/v1/groups/create'],
  update_group: ['POST', '/admin/v1/groups/update'],
  delete_group: ['POST', '/admin/v1/groups/delete'],
  team_projects: ['GET', '/admin/v1/projects'],
  team_project: ['GET', '/admin/v1/projects/{name}'],
  create_project: ['POST', '/admin/v1/projects/create'],
  update_project: ['POST', '/admin/v1/projects/update'],
  delete_project: ['POST', '/admin/v1/projects/delete'],
  grant_project_member: ['POST', '/admin/v1/projects/members/grant'],
  revoke_project_member: ['POST', '/admin/v1/projects/members/revoke'],
  team_keys: ['GET', '/admin/v1/keys'],
  team_key: ['GET', '/admin/v1/keys/{id}'],
  disable_key: ['POST', '/admin/v1/keys/disable'],
  budgets: ['GET', '/admin/v1/budgets'],
  my_budgets: ['GET', '/admin/v1/my/budgets'],
}
const BROWSER_ROUTES: Record<string, [Method, string]> = {
  bootstrap: ['POST', '/admin/v1/bootstrap'],
  sign_in: ['POST', '/admin/v1/sign-in'],
  sign_out: ['POST', '/admin/v1/sign-out'],
  change_my_password: ['POST', '/admin/v1/my/password'],
  create_my_token: ['POST', '/admin/v1/my/tokens'],
  create_my_key: ['POST', '/admin/v1/my/keys'],
  derive_my_key: ['POST', '/admin/v1/my/keys/derive'],
  rotate_my_key: ['POST', '/admin/v1/my/keys/rotate'],
  narrow_my_key: ['POST', '/admin/v1/my/keys/narrow'],
  create_user: ['POST', '/admin/v1/users'],
  change_user_role: ['POST', '/admin/v1/users/role'],
  reset_user_password: ['POST', '/admin/v1/users/reset-password'],
  enable_user: ['POST', '/admin/v1/users/enable'],
  create_key: ['POST', '/admin/v1/keys'],
  derive_key: ['POST', '/admin/v1/keys/derive'],
  rotate_key: ['POST', '/admin/v1/keys/rotate'],
  change_key_access: ['POST', '/admin/v1/keys/access'],
  create_budget: ['POST', '/admin/v1/budgets/create'],
  update_budget: ['POST', '/admin/v1/budgets/update'],
  delete_budget: ['POST', '/admin/v1/budgets/delete'],
  reset_budget: ['POST', '/admin/v1/budgets/reset'],
  create_my_budget: ['POST', '/admin/v1/my/budgets/create'],
  update_my_budget: ['POST', '/admin/v1/my/budgets/update'],
  delete_my_budget: ['POST', '/admin/v1/my/budgets/delete'],
  reset_my_budget: ['POST', '/admin/v1/my/budgets/reset'],
  set_price_override: ['POST', '/admin/v1/pricing/overrides/set'],
  delete_price_override: ['POST', '/admin/v1/pricing/overrides/delete'],
  live_stream: ['GET', '/admin/v1/live/stream'],
  my_live_stream: ['GET', '/admin/v1/my/live/stream'],
}

const contractOperations = (): Operation[] => parseOperations(readFileSync(join(process.cwd(), '..', 'api/admin/openapi.yaml'), 'utf8'))

describe('the operation parser (counter-examples)', () => {
  test('it attributes each flag to its own operation', () => {
    const yaml = [
      'openapi: 3.1.0',
      'paths:',
      '  /admin/v1/a:',
      '    get:',
      '      operationId: read_a',
      '      x-cli: {}',
      '    post:',
      '      operationId: write_a',
      '      x-browser-only: true',
      '      x-cli: {}',
      '  /admin/v1/extra:',
      '    post:',
      '      operationId: extra',
      '  /admin/v1/b:',
      '    post:',
      '      operationId: write_b',
      'components:',
      '  schemas:',
      '    X:',
      '      operationId: not_an_operation',
    ].join('\n')
    expect(parseOperations(yaml)).toEqual([
      { id: 'read_a', method: 'GET', path: '/admin/v1/a', browserOnly: false },
      { id: 'write_a', method: 'POST', path: '/admin/v1/a', browserOnly: true },
      { id: 'extra', method: 'POST', path: '/admin/v1/extra', browserOnly: false },
      { id: 'write_b', method: 'POST', path: '/admin/v1/b', browserOnly: false },
    ])
  })

  test('a flag nested deeper than the operation, or in a later path, is not the operation\'s own', () => {
    const yaml = [
      'paths:',
      '  /admin/v1/a:',
      '    get:',
      '      operationId: read_a',
      '      responses:',
      '        x-browser-only: true',
      '  /admin/v1/b:',
      '    summary: no operation here',
      '    x-browser-only: true',
      '  /admin/v1/c:',
      '    post:',
      '      operationId: write_c',
    ].join('\n')
    expect(parseOperations(yaml)).toEqual([
      { id: 'read_a', method: 'GET', path: '/admin/v1/a', browserOnly: false },
      { id: 'write_c', method: 'POST', path: '/admin/v1/c', browserOnly: false },
    ])
  })
})

describe('every contract operation is covered by the route table', () => {
  const ops = contractOperations()
  const wired = Object.keys(routeTable)

  test('operation ids are unique and every operation has an id', () => {
    expect(ops.every((o) => o.id !== '')).toBe(true)
    expect(new Set(ops.map((o) => o.id)).size).toBe(ops.length)
  })

  test('the 58 ordinary routes and the 29 browser-only routes together are exactly the 87 keys of the route table', () => {
    const ordinaryIds = Object.keys(ORDINARY_ROUTES)
    const browserIds = Object.keys(BROWSER_ROUTES)
    expect(ordinaryIds).toHaveLength(58)
    expect(browserIds).toHaveLength(29)
    expect(ordinaryIds.filter((id) => browserIds.includes(id))).toEqual([])
    expect([...ordinaryIds, ...browserIds].sort()).toEqual(wired.sort())
    expect(wired).toHaveLength(87)
  })

  test('every route has the method, path template and browser flag the table of this test says', () => {
    for (const [id, [method, path]] of Object.entries(ORDINARY_ROUTES)) expect(routeTable[id as keyof typeof routeTable], id).toEqual({ method, path })
    for (const [id, [method, path]] of Object.entries(BROWSER_ROUTES)) expect(routeTable[id as keyof typeof routeTable], id).toEqual({ method, path, browserOnly: true })
  })

  test('contract -> table: every contract operation is wired, with the same method, path and flag', () => {
    for (const op of ops) {
      const route: { method: string; path: string; browserOnly?: true } | undefined = (routeTable as Record<string, { method: string; path: string; browserOnly?: true }>)[op.id]
      expect({ method: op.method, path: op.path, browserOnly: op.browserOnly }, op.id).toEqual({ method: route?.method, path: route?.path, browserOnly: route?.browserOnly === true })
    }
  })

  test('table -> contract: every wired operation is in the contract', () => {
    const ids = ops.map((o) => o.id)
    for (const id of wired) expect(ids, id).toContain(id)
  })

  test('the contract has 87 operations: 33 reads, 25 ordinary writes and 29 browser-only, and all of them are wired', () => {
    expect(ops).toHaveLength(87)
    expect(ops.filter((o) => !o.browserOnly && o.method === 'GET')).toHaveLength(33)
    expect(ops.filter((o) => !o.browserOnly && o.method === 'POST')).toHaveLength(25)
    expect(ops.filter((o) => o.browserOnly)).toHaveLength(29)
    expect(wired).toHaveLength(87)
  })
})

const world = createWorld()
const FREE = { input: 0, output: 0, cache_read: 0, cache_write: 0, cache_write_1h: 0, tiers: [] }
const MANUAL = { account: null, upstream_model: 'm', price: { currency: 'USD', ...FREE }, price_rate: null, revision: 1, updated_at: '2030-01-01T00:00:00Z', problem: null }
const RATED = { account: 'a', price_rate: '0.5', origin: 'store' as const }
const PRICING_ANSWER = { ...(await createWorld({ pricing: 'unpriced' }).pricing()), overrides: [MANUAL], account_rates: [RATED] }
const PRICED = PRICING_ANSWER.models.find((m) => m.accounts.length > 0)!
const accountRows = await world.accounts()
const accountDetail = await world.account(accountRows.accounts[0].id)

const CALL_ID = 'req-1@2030-01-01T00:00:00.000000000Z'
const callFields = {
  id: CALL_ID.split('@')[0],
  process_start: '2030-01-01T00:00:00.000000000Z',
  started_at: '2030-01-01T00:00:01.000000000Z',
  ended_at: '2030-01-01T00:00:02.000000000Z',
  project: null,
  declared_project: null,
  key_id: null,
  session: null,
  call_kind: null,
  protocol: null,
  ingress: null,
  stream: false,
  cache_hit: false,
  direct_key: false,
  model: 'm',
  served_model: 'm',
  policy: null,
  policy_source: null,
  deadline_s: null,
  deadline_source: null,
  outcome: 'success',
  reason: null,
  code: null,
  stop: 'answered',
  status: 200,
  segment: 'first_try',
  attempts: 1,
  failed_attempts: 0,
  blocked_failures: null,
  switches: 0,
  queued_ms: 0,
  waited_ms: 0,
  duration_ms: 1000,
  usage: {},
  cost_micros: null,
  list_cost_micros: null,
  failed_cost_micros: null,
  blocked_cost_micros: null,
  pricing_status: null,
  list_unpriced: null,
  attempt_path: null,
  account: 'a',
  events: null,
  phase: null,
  stage: null,
  phase_ms: null,
  next_attempt_at: null,
  last_failure: null,
} satisfies components['schemas']['CallFields']
const PRICING_OFF = { currency: null, display_currency: null, display_rate: null, display_rate_source: null, display_rate_at: null, display_rate_stale: null }
const callDetail = {
  ...callFields,
  snapshot_at: '2030-01-01T00:00:03.000000000Z',
  ...PRICING_OFF,
  price_version: null,
  message: null,
  upstream_error_body: null,
  sent_headers: null,
  released_at: null,
  keepalives: null,
  retry_after_s: null,
  attempt_records: null,
  waits: null,
  skips: null,
  omitted_attempts: null,
  omitted_waits: null,
  omitted_skips: null,
  detail_available: false,
  stats: null,
  summaries: null,
} satisfies components['schemas']['CallDetail']

const SNAPSHOT = '2030-01-01T00:00:03.000000000Z'
const WINDOW = { from: '2029-12-31T00:00:03.000000000Z', to: SNAPSHOT, requested_from: null, period: 'last:24h', clipped: false }
const METRICS = {
  calls: 3,
  segments: { first_try: 2, recovered: 1, not_recovered: 0, other: 0, undetermined: 0 },
  outcomes: { success: 3 },
  codes: {},
  attempts: 4,
  failed_attempts: 1,
  blocked_failures: 0,
  blocked_by_category: {},
  switches: 1,
  switched_calls: 1,
  queued_calls: 1,
  waited_calls: 1,
  call_hours: 0.01,
  sessions: 1,
  usage: { input_tokens: { value: 1200, unit: 'token', source: 'measured' }, output_tokens: { value: 0, unit: 'token', source: 'unavailable' } },
  cost_micros: null,
  list_cost_micros: null,
  failed_cost_micros: null,
  blocked_cost_micros: null,
  unpriced_calls: null,
  list_unpriced_calls: null,
  cost_missing_calls: null,
  waits_partial: false,
  last_call_at: SNAPSHOT,
} satisfies Omit<components['schemas']['StatsMetrics'], 'waits'>
const WAITS = { admission: { count: 1, total_ms: 40, median_ms: 40, p95_ms: 40, max_ms: 40 } }
const BUCKET = { from: WINDOW.from, to: WINDOW.to, calls: 3, segments: METRICS.segments, cost_micros: null, list_cost_micros: null }

const STATUS = {
  version: '0.2.7',
  process_start: '2030-01-01T00:00:00.000000000Z',
  snapshot_at: SNAPSHOT,
  in_flight: 1,
  queued: 0,
  accounts: { total: 2, callable: 1, needs_person: ['b'] },
  models_without_callable: [],
  running_projects: ['alpha'],
  last_reload: null,
} satisfies components['schemas']['Status']

const REFRESHED = { account: 'a', result: 'succeeded', discovery: { models: ['m'], fetched_at: SNAPSHOT, attempted_at: SNAPSHOT, last_error: null, last_error_status: null } }
const APPLIED = { account: 'a', result: 'applied', reload: { results: [{ source: 'godwit.yaml', result: 'applied', reason: null }], watch_errors: [] } }

interface Row {
  id: string
  template: string
  url: string
  method: Method
  query: string
  body?: unknown
  answer: unknown
  call: () => Promise<unknown>
  resolvesToNothing?: true
}

const ACCOUNT_ID = 'a.b@c:d%e'
const ACCOUNT_ID_ENCODED = 'a.b%40c%3Ad%25e'
const CALL_ID_ENCODED = 'req-1%402030-01-01T00%3A00%3A00.000000000Z'

const ADMIN_TOKEN = { id: 'tok_1', prefix: 'gwa_fixture1', name: 'ci', permissions: ['gateway.read'], created_at: '2030-01-01T00:00:00Z', expires_at: null, status: 'active' } satisfies components['schemas']['AdminTokenItem']

const memberWorld = createWorld({ me: MEMBER_ID })
const USER = await world.teamUser(MEMBER_ID)
const GROUP = await world.teamGroup('lab')
const PROJECT = await world.teamProject('lab/eval')
const KEY = await world.teamKey('key_lin_main')
const MY_KEY = await memberWorld.myKey('key_lin_main')
const MY_PROJECT = await memberWorld.myProject('lab/eval')
const MY_CALLS = await memberWorld.myCalls({ limit: 1 })
const MY_STATS = await memberWorld.myCallsStats({ dimension: 'model' })
const MY_CALL = { ...(await memberWorld.myCall(MY_CALLS.rows[0].id)), id: CALL_ID.split('@')[0] }
const PASSWORD = '  pass with spaces '
const ACCESS = { bound_project: 'beta', model_access: { models: ['m'] }, expires_at: null }
const ENDED_KEY = { id: 'key_lin_main', result: 'disabled' }
const PAIR = { user_id: 'u1', project: 'lab/eval' }
const budgetsWorld = createWorld({ me: 'usr_lin', pricing: 'on', budgets: 'on' })
const BUDGETS = await budgetsWorld.budgets()
const BUDGET = BUDGETS.rules.find((r) => r.id === 'bud_betaweek')!
const MY_BUDGETS = await budgetsWorld.myBudgets()
const MY_BUDGET = MY_BUDGETS.own.find((r) => r.id === 'bud_minemain')!
const COUNTED = { model_pattern: 'glm-*', metric: 'tokens' as const, cap: 111, cycle: 'hours' as const, cycle_hours: 5 }

const reads = (id: string, template: string, url: string, answer: unknown, call: () => Promise<unknown>): Row => ({ id, template, url, method: 'GET', query: url.split('?')[1] ?? '', answer, call })
const writes = <B,>(id: string, url: string, body: B, answer: unknown, call: (body: B) => Promise<unknown>): Row => ({ id, template: url, url, method: 'POST', query: '', body, answer, call: () => call(body) })

const TEAM_ROWS: Row[] = [
  reads('team_users', '/admin/v1/users', '/admin/v1/users', { users: [USER] }, () => routes.teamUsers()),
  reads('team_user', '/admin/v1/users/{id}', '/admin/v1/users/usr_lin', USER, () => routes.teamUser('usr_lin')),
  writes('create_user', '/admin/v1/users', { username: 'lin', role: 'member', password: PASSWORD }, USER, routes.createUser),
  writes('change_user_role', '/admin/v1/users/role', { id: 'usr_lin', role: 'admin' }, USER, routes.changeUserRole),
  writes('reset_user_password', '/admin/v1/users/reset-password', { id: 'usr_lin', password: PASSWORD }, USER, routes.resetUserPassword),
  writes('enable_user', '/admin/v1/users/enable', { id: 'usr_lin', password: PASSWORD }, USER, routes.enableUser),
  writes('disable_user', '/admin/v1/users/disable', { id: 'usr_lin' }, USER, routes.disableUser),
  writes('change_user_access', '/admin/v1/users/access', { id: 'usr_lin', extra_sources: { accounts: ['a'] }, restrict_models: null }, USER, routes.changeUserAccess),
  reads('team_groups', '/admin/v1/groups', '/admin/v1/groups', { groups: [GROUP] }, () => routes.teamGroups()),
  reads('team_group', '/admin/v1/groups/{name}', '/admin/v1/groups/lab', GROUP, () => routes.teamGroup('lab')),
  writes('create_group', '/admin/v1/groups/create', { name: 'lab', source_access: { source_tags: ['cn'] }, model_access: { all: true } }, GROUP, routes.createGroup),
  writes('update_group', '/admin/v1/groups/update', { name: 'old', new_name: 'lab', members: ['usr_lin'] }, GROUP, routes.updateGroup),
  writes('delete_group', '/admin/v1/groups/delete', { name: 'lab' }, { name: 'lab', result: 'deleted' }, routes.deleteGroup),
  reads('team_projects', '/admin/v1/projects', '/admin/v1/projects', { projects: [PROJECT] }, () => routes.teamProjects()),
  reads('team_project', '/admin/v1/projects/{name}', '/admin/v1/projects/lab%2Feval', PROJECT, () => routes.teamProject('lab/eval')),
  writes('create_project', '/admin/v1/projects/create', { name: 'lab/eval', models: ['m'], deadline: null }, PROJECT, routes.createProject),
  writes('update_project', '/admin/v1/projects/update', { name: 'lab/eval', max_concurrency: 4 }, PROJECT, routes.updateProject),
  writes('delete_project', '/admin/v1/projects/delete', { name: 'lab/eval' }, { name: 'lab/eval', result: 'deleted' }, routes.deleteProject),
  writes('grant_project_member', '/admin/v1/projects/members/grant', PAIR, { ...PAIR, result: 'granted' }, routes.grantProjectMember),
  writes('revoke_project_member', '/admin/v1/projects/members/revoke', PAIR, { ...PAIR, result: 'revoked' }, routes.revokeProjectMember),
  reads('team_keys', '/admin/v1/keys', '/admin/v1/keys?include_archived=true&owner=usr_lin', { keys: [KEY] }, () => routes.teamKeys({ owner: 'usr_lin', include_archived: true })),
  reads('team_key', '/admin/v1/keys/{id}', '/admin/v1/keys/key_lin_main', KEY, () => routes.teamKey('key_lin_main')),
  writes('create_key', '/admin/v1/keys', { owner_id: 'usr_lin', name: 'workstation', ...ACCESS }, { key: 'gwk_example', item: KEY }, routes.createKey),
  writes('derive_key', '/admin/v1/keys/derive', { parent_id: 'key_x', name: 'workstation', ...ACCESS }, { key: 'gwk_example', item: KEY }, routes.deriveKey),
  writes('rotate_key', '/admin/v1/keys/rotate', { id: 'key_lin_main' }, { key: 'gwk_example', item: KEY }, routes.rotateKey),
  writes('change_key_access', '/admin/v1/keys/access', { id: 'key_lin_main', projects: ['beta'], no_project: 'allow' as const }, KEY, routes.changeKeyAccess),
  writes('disable_key', '/admin/v1/keys/disable', { id: 'key_lin_main' }, ENDED_KEY, routes.disableKey),
  reads('my_sources', '/admin/v1/my/sources', '/admin/v1/my/sources', await memberWorld.mySources(), () => routes.mySources()),
  reads('my_projects', '/admin/v1/my/projects', '/admin/v1/my/projects', { projects: [MY_PROJECT] }, () => routes.myProjects()),
  reads('my_project', '/admin/v1/my/projects/{name}', '/admin/v1/my/projects/lab%2Feval', MY_PROJECT, () => routes.myProject('lab/eval')),
  reads('my_calls', '/admin/v1/my/calls', '/admin/v1/my/calls?key_id=key_lin_main&limit=1&outcome=success&period=last%3A24h', MY_CALLS, () => routes.myCalls({ period: 'last:24h', outcome: 'success', key_id: 'key_lin_main', limit: 1 })),
  reads('my_calls_stats', '/admin/v1/my/calls/stats', '/admin/v1/my/calls/stats?dimension=model&period=last%3A24h', MY_STATS, () => routes.myCallsStats({ period: 'last:24h', dimension: 'model' })),
  reads('my_call', '/admin/v1/my/calls/{id}', `/admin/v1/my/calls/${CALL_ID_ENCODED}`, MY_CALL, () => routes.myCall(CALL_ID)),
  reads('my_keys', '/admin/v1/my/keys', '/admin/v1/my/keys?include_archived=true', { keys: [MY_KEY] }, () => routes.myKeys({ include_archived: true })),
  reads('my_key', '/admin/v1/my/keys/{id}', '/admin/v1/my/keys/key_lin_main', MY_KEY, () => routes.myKey('key_lin_main')),
  writes('create_my_key', '/admin/v1/my/keys', { name: 'workstation', ...ACCESS }, { key: 'gwk_example', item: MY_KEY }, routes.createMyKey),
  writes('derive_my_key', '/admin/v1/my/keys/derive', { parent_id: 'key_x', name: 'workstation' }, { key: 'gwk_example', item: MY_KEY }, routes.deriveMyKey),
  writes('rotate_my_key', '/admin/v1/my/keys/rotate', { id: 'key_lin_main' }, { key: 'gwk_example', item: MY_KEY }, routes.rotateMyKey),
  writes('narrow_my_key', '/admin/v1/my/keys/narrow', { id: 'key_lin_main', projects: ['beta'] }, MY_KEY, routes.narrowMyKey),
  writes('disable_my_key', '/admin/v1/my/keys/disable', { id: 'key_lin_main' }, ENDED_KEY, routes.disableMyKey),
  reads('budgets', '/admin/v1/budgets', '/admin/v1/budgets', BUDGETS, () => routes.budgets()),
  writes('create_budget', '/admin/v1/budgets/create', { user_id: 'usr_lin', ...COUNTED }, BUDGET, routes.createBudget),
  writes('update_budget', '/admin/v1/budgets/update', { id: BUDGET.id, cap: 0, enforce: false }, BUDGET, routes.updateBudget),
  writes('delete_budget', '/admin/v1/budgets/delete', { id: BUDGET.id }, { id: BUDGET.id, result: 'deleted' }, routes.deleteBudget),
  writes('reset_budget', '/admin/v1/budgets/reset', { id: BUDGET.id }, BUDGET, routes.resetBudget),
  reads('my_budgets', '/admin/v1/my/budgets', '/admin/v1/my/budgets', MY_BUDGETS, () => routes.myBudgets()),
  writes('create_my_budget', '/admin/v1/my/budgets/create', { key_id: 'key_lin_main', ...COUNTED }, MY_BUDGET, routes.createMyBudget),
  writes('update_my_budget', '/admin/v1/my/budgets/update', { id: MY_BUDGET.id, note: '' }, MY_BUDGET, routes.updateMyBudget),
  writes('delete_my_budget', '/admin/v1/my/budgets/delete', { id: MY_BUDGET.id }, { id: MY_BUDGET.id, result: 'deleted' }, routes.deleteMyBudget),
  writes('reset_my_budget', '/admin/v1/my/budgets/reset', { id: MY_BUDGET.id }, MY_BUDGET, routes.resetMyBudget),
]

const FRAMES = 'event: frame\ndata: {}\n\n'
const ROWS: Row[] = [
  ...TEAM_ROWS,
  writes('reset_breaker', '/admin/v1/accounts/reset-breaker', { account: 'a' }, { account: 'a', reset: true, breaker: { ...accountRows.accounts[0].breaker, state: 'open' } }, routes.resetBreaker),
  writes('set_price_override', '/admin/v1/pricing/overrides/set', { account: 'a', upstream_model: 'm', expected_revision: null, price: { currency: 'USD', ...FREE } }, { revision: 7, price_version: 'v' }, routes.setPriceOverride),
  writes('delete_price_override', '/admin/v1/pricing/overrides/delete', { account: 'a', expected_revision: 7 }, { revision: null, price_version: 'v' }, routes.deletePriceOverride),
  reads('live_stream', '/admin/v1/live/stream', '/admin/v1/live/stream', FRAMES, () => routes.liveStream()),
  reads('my_live_stream', '/admin/v1/my/live/stream', '/admin/v1/my/live/stream', FRAMES, () => routes.myLiveStream()),
  { id: 'status', template: '/admin/v1/status', url: '/admin/v1/status', method: 'GET', query: '', answer: STATUS, call: () => routes.status() },
  { id: 'config', template: '/admin/v1/config', url: '/admin/v1/config', method: 'GET', query: '', answer: CONFIG, call: () => routes.config() },
  { id: 'plugins', template: '/admin/v1/plugins', url: '/admin/v1/plugins', method: 'GET', query: '', answer: PLUGINS, call: () => routes.plugins() },
  { id: 'capabilities', template: '/admin/v1/capabilities', url: '/admin/v1/capabilities', method: 'GET', query: '', answer: CAPABILITIES, call: () => routes.capabilities() },
  { id: 'accounts', template: '/admin/v1/accounts', url: '/admin/v1/accounts', method: 'GET', query: '', answer: accountRows, call: () => routes.accounts() },
  {
    id: 'account',
    template: '/admin/v1/accounts/{id}',
    url: `/admin/v1/accounts/${ACCOUNT_ID_ENCODED}`,
    method: 'GET',
    query: '',
    answer: { ...accountDetail, id: ACCOUNT_ID },
    call: () => routes.account(ACCOUNT_ID),
  },
  { id: 'presets', template: '/admin/v1/presets', url: '/admin/v1/presets', method: 'GET', query: '', answer: { presets: PRESETS }, call: () => routes.presets() },
  { id: 'pricing', template: '/admin/v1/pricing', url: '/admin/v1/pricing', method: 'GET', query: '', answer: PRICING_ANSWER, call: () => fetchPricing(routes) },
  { id: 'counters', template: '/admin/v1/counters', url: '/admin/v1/counters', method: 'GET', query: '', answer: { counters: [{ slot: 'cache', plugin: 'cache/memory', event: 'hit', count: 3 }] }, call: () => routes.counters() },
  {
    id: 'calls',
    template: '/admin/v1/calls',
    url: '/admin/v1/calls?limit=50&offset=100&outcome=success&period=last%3A24h',
    method: 'GET',
    query: 'limit=50&offset=100&outcome=success&period=last%3A24h',
    answer: { snapshot_at: SNAPSHOT, ...PRICING_OFF, window: WINDOW, total: 1, offset: 100, limit: 50, rows: [callFields] },
    call: () => routes.calls({ period: 'last:24h', outcome: 'success', limit: 50, offset: 100 }),
  },
  {
    id: 'calls_stats',
    template: '/admin/v1/calls/stats',
    url: '/admin/v1/calls/stats?dimension=account&period=last%3A24h',
    method: 'GET',
    query: 'dimension=account&period=last%3A24h',
    answer: { snapshot_at: SNAPSHOT, ...PRICING_OFF, window: WINDOW, bucket_ms: 3_600_000, total: { ...METRICS, waits: WAITS }, groups: [{ ...METRICS, key: 'a', buckets: [BUCKET] }], buckets: [BUCKET] },
    call: () => routes.callsStats({ period: 'last:24h', dimension: 'account' }),
  },
  { id: 'call_detail', template: '/admin/v1/calls/{id}', url: `/admin/v1/calls/${CALL_ID_ENCODED}`, method: 'GET', query: '', answer: callDetail, call: () => routes.call(CALL_ID) },
  {
    id: 'events',
    template: '/admin/v1/events',
    url: '/admin/v1/events?kind=quota_exhausted%2Crate_limited&limit=20&ongoing=false&period=last%3A7d',
    method: 'GET',
    query: 'kind=quota_exhausted%2Crate_limited&limit=20&ongoing=false&period=last%3A7d',
    answer: eventsAnswer({ period: 'last:7d', limit: 20 }),
    call: () => routes.events({ period: 'last:7d', kind: 'quota_exhausted,rate_limited', ongoing: false, limit: 20 }),
  },
  { id: 'event_detail', template: '/admin/v1/events/{id}', url: `/admin/v1/events/${EVENT_IDS.rate}`, method: 'GET', query: '', answer: eventDetail(EVENT_IDS.rate), call: () => routes.event(EVENT_IDS.rate) },
  {
    id: 'clear_cooldown',
    template: '/admin/v1/accounts/clear-cooldown',
    url: '/admin/v1/accounts/clear-cooldown',
    method: 'POST',
    query: '',
    body: { account: 'a' },
    answer: { account: 'a', cleared: { account_cooldown: true, model_cooldowns: 2 }, remaining: { credential_locked: false, breaker: 'closed', breaker_open_until: null } },
    call: () => routes.clearCooldown({ account: 'a' }),
  },
  {
    id: 'restore',
    template: '/admin/v1/accounts/restore',
    url: '/admin/v1/accounts/restore',
    method: 'POST',
    query: '',
    body: { account: 'a' },
    answer: { account: 'a', result: 'restored', quota: null },
    call: () => routes.restore({ account: 'a' }),
  },
  { id: 'refresh_models', template: '/admin/v1/accounts/refresh-models', url: '/admin/v1/accounts/refresh-models', method: 'POST', query: '', body: { account: 'a' }, answer: REFRESHED, call: () => routes.refreshModels({ account: 'a' }) },
  { id: 'reload', template: '/admin/v1/reload', url: '/admin/v1/reload', method: 'POST', query: '', answer: { results: [{ source: 'godwit.yaml', result: 'applied', reason: null }], watch_errors: [] }, call: () => routes.reload() },
  {
    id: 'create_account',
    template: '/admin/v1/accounts/create',
    url: '/admin/v1/accounts/create',
    method: 'POST',
    query: '',
    body: { account: 'a', preset: 'openai', definition: { adapter: 'openai-compat', credential: 'k' } },
    answer: APPLIED,
    call: () => routes.createAccount({ account: 'a', preset: 'openai', definition: { adapter: 'openai-compat', credential: 'k' } }),
  },
  {
    id: 'update_account',
    template: '/admin/v1/accounts/update',
    url: '/admin/v1/accounts/update',
    method: 'POST',
    query: '',
    body: { account: 'a', patch: { weight: 2, proxy: null } },
    answer: APPLIED,
    call: () => routes.updateAccount({ account: 'a', patch: { weight: 2, proxy: null } }),
  },
  { id: 'delete_account', template: '/admin/v1/accounts/delete', url: '/admin/v1/accounts/delete', method: 'POST', query: '', body: { account: 'a' }, answer: { account: 'a', result: 'applied', reload: APPLIED.reload }, call: () => routes.deleteAccount({ account: 'a' }) },
  {
    id: 'codex_login_start',
    template: '/admin/v1/codex/login/start',
    url: '/admin/v1/codex/login/start',
    method: 'POST',
    query: '',
    body: { account: 'a', models: ['gpt-5.5-codex'], settings: { weight: 2 } },
    answer: { session: 's', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: SNAPSHOT },
    call: () => routes.startCodexLogin({ account: 'a', models: ['gpt-5.5-codex'], settings: { weight: 2 } }),
  },
  {
    id: 'codex_login_relogin',
    template: '/admin/v1/codex/login/relogin',
    url: '/admin/v1/codex/login/relogin',
    method: 'POST',
    query: '',
    body: { account: 'a' },
    answer: { session: 's', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: SNAPSHOT },
    call: () => routes.startCodexRelogin({ account: 'a' }),
  },
  { id: 'codex_login_status', template: '/admin/v1/codex/login/status', url: '/admin/v1/codex/login/status', method: 'POST', query: '', body: { session: 's' }, answer: { session: 's', account: 'a', status: 'pending' }, call: () => routes.codexLoginStatus({ session: 's' }) },
  { id: 'codex_login_cancel', template: '/admin/v1/codex/login/cancel', url: '/admin/v1/codex/login/cancel', method: 'POST', query: '', body: { session: 's' }, answer: { session: 's', account: 'a', status: 'cancelled' }, call: () => routes.cancelCodexLogin({ session: 's' }) },
  {
    id: 'sign_in',
    template: '/admin/v1/sign-in',
    url: '/admin/v1/sign-in',
    method: 'POST',
    query: '',
    body: { username: 'root', password: '  pass with spaces ' },
    answer: { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false },
    call: () => backend.signIn({ username: 'root', password: '  pass with spaces ' }),
    resolvesToNothing: true,
  },
  {
    id: 'bootstrap',
    template: '/admin/v1/bootstrap',
    url: '/admin/v1/bootstrap',
    method: 'POST',
    query: '',
    body: { bootstrap_token: 'code', username: 'root', password: '  pass with spaces ' },
    answer: { result: 'initialized', actor: { id: 'usr_1', username: 'root', role: 'admin' } },
    call: () => backend.bootstrap({ bootstrap_token: 'code', username: 'root', password: '  pass with spaces ' }),
    resolvesToNothing: true,
  },
  {
    id: 'change_my_password',
    template: '/admin/v1/my/password',
    url: '/admin/v1/my/password',
    method: 'POST',
    query: '',
    body: { current_password: ' old one ', new_password: ' new one ' },
    answer: { result: 'password_changed' },
    call: () => backend.changeMyPassword({ current_password: ' old one ', new_password: ' new one ' }),
    resolvesToNothing: true,
  },
  { id: 'my_tokens', template: '/admin/v1/my/tokens', url: '/admin/v1/my/tokens', method: 'GET', query: '', answer: { tokens: [ADMIN_TOKEN] }, call: () => routes.myTokens() },
  {
    id: 'create_my_token',
    template: '/admin/v1/my/tokens',
    url: '/admin/v1/my/tokens',
    method: 'POST',
    query: '',
    body: { name: 'ci', permissions: ['gateway.read'], expires_at: null },
    answer: { token: 'gwa_example', item: ADMIN_TOKEN },
    call: () => routes.createMyToken({ name: 'ci', permissions: ['gateway.read'], expires_at: null }),
  },
  { id: 'revoke_my_token', template: '/admin/v1/my/tokens/revoke', url: '/admin/v1/my/tokens/revoke', method: 'POST', query: '', body: { id: 'tok_1' }, answer: { id: 'tok_1', result: 'revoked' }, call: () => routes.revokeMyToken({ id: 'tok_1' }) },
  { id: 'sign_out', template: '/admin/v1/sign-out', url: '/admin/v1/sign-out', method: 'POST', query: '', answer: { result: 'signed_out' }, call: () => backend.signOut(), resolvesToNothing: true },
]

interface Seen {
  url: string
  init: RequestInit
}
function stub(answer: unknown): Seen[] {
  const seen: Seen[] = []
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    seen.push({ url, init })
    return answer === FRAMES ? new Response(FRAMES, { headers: { 'content-type': 'text/event-stream; charset=utf-8' } }) : new Response(JSON.stringify(answer), { status: 200 })
  })
  return seen
}
afterEach(() => vi.unstubAllGlobals())

const lowered = (headers: unknown): Record<string, string> => Object.fromEntries(Object.entries(headers as Record<string, string>).map(([k, v]) => [k.toLowerCase(), v]))

describe('the request each of the 87 routes sends', () => {
  test('the rows cover every route of the table exactly once', () => {
    expect(ROWS.map((r) => r.id).sort()).toEqual(Object.keys(routeTable).sort())
    expect(ROWS).toHaveLength(87)
  })

  test.each(ROWS.map((r) => [r.id, r] as const))('%s: the template is the table\'s, the instance URL is separate', (_id, row) => {
    const route = routeTable[row.id as keyof typeof routeTable]
    expect(route.path).toBe(row.template)
    expect(route.method).toBe(row.method)
    const [path, query = ''] = row.url.split('?')
    expect(query).toBe(row.query)
    if (row.template.includes('{')) {
      expect(path).not.toContain('{')
      expect(path.split('/').length).toBe(row.template.split('/').length)
      expect(path.startsWith(row.template.slice(0, row.template.indexOf('{')))).toBe(true)
    } else expect(path).toBe(row.template)
  })

  test.each(ROWS.map((r) => [r.id, r] as const))('%s: method, URL, query, body, same-origin cookies, the headers of its answer, no handwritten credentials, exactly one request', async (_id, row) => {
    const seen = stub(row.answer)
    const result = await row.call()
    expect(seen).toHaveLength(1)
    const { url, init } = seen[0]
    expect(url).toBe(row.url)
    expect(url.includes('?') ? url.slice(url.indexOf('?') + 1) : '').toBe(row.query)
    expect(init.method ?? 'GET').toBe(row.method)
    expect(init.credentials).toBe('same-origin')
    const headers = lowered(init.headers)
    expect(headers.accept).toBe(row.answer === FRAMES ? 'text/event-stream' : 'application/json')
    if (row.method === 'POST') expect(headers['content-type']).toBe('application/json')
    else expect(headers['content-type']).toBeUndefined()
    for (const forbidden of ['authorization', 'x-godwit-admin-secret', 'cookie']) expect(headers[forbidden]).toBeUndefined()
    if (row.body === undefined) expect(init.body).toBeUndefined()
    else expect(init.body).toBe(JSON.stringify(row.body))
    if (row.resolvesToNothing) expect(result).toBeUndefined()
    else if (row.answer === FRAMES) expect(await new Response(result as ReadableStream).text()).toBe(FRAMES)
    else expect(result).toEqual(row.answer)
  })

  test('a read passes the same-origin check of the URL: no scheme, no host, no protocol-relative start', () => {
    for (const row of ROWS) {
      expect(row.url, row.id).toMatch(/^\/admin\/v1\//)
      expect(row.url, row.id).not.toMatch(/^\/\//)
      expect(new URL(row.url, 'http://console.test').origin, row.id).toBe('http://console.test')
    }
  })

  test.each([
    ['no price version', { price_version: undefined }],
    ['a rate that is a number', { display_rate: 7.1 }],
    ['a stale flag that is not one', { display_rate_stale: 'no' }],
    ['a conversion rate without its source', { conversion_rates: [{ currency: 'CNY', rate: '7.1', rate_at: null }] }],
    ['a price without its tiers', { models: [{ upstream_model: 'm', list_price: { ...FREE, tiers: undefined }, accounts: [] }] }],
    ['an account that is not a row', { models: [{ upstream_model: 'm', list_price: null, accounts: ['a'] }] }],
    ['no list of manual prices', { overrides: undefined }],
    ['a manual price without its revision', { overrides: [{ ...MANUAL, revision: undefined }] }],
    ['a manual price without its tiers', { overrides: [{ ...MANUAL, price: { ...MANUAL.price, tiers: undefined } }] }],
    ['a rate of an account without its value', { account_rates: [{ ...RATED, price_rate: undefined }] }],
    ['no source of the list price', { models: [{ ...PRICED, list_price_source: undefined }] }],
    ['a list price that says no origin', { models: [{ ...PRICED, list_price_origin: undefined }] }],
    ['a price that says no origin', { models: [{ ...PRICED, accounts: [{ ...PRICED.accounts[0], price_origin: undefined }] }] }],
  ])('pricing with %s is a bad answer', async (_what, wrong) => {
    stub({ ...PRICING_ANSWER, ...wrong })
    await expect(fetchPricing(routes)).rejects.toEqual({ code: 'bad_answer', status: 200 })
  })

  test.each(['live_stream', 'my_live_stream'])('%s: an answer that is no event stream is a bad answer', async (id) => {
    stub({})
    await expect(ROWS.find((r) => r.id === id)!.call()).rejects.toEqual({ code: 'bad_answer', status: 200 })
  })

  test('calls_stats keeps total.waits, and an answer without it is a bad answer', async () => {
    const row = ROWS.find((r) => r.id === 'calls_stats')!
    const answer = row.answer as { total: Record<string, unknown> }
    stub(answer)
    await expect(row.call()).resolves.toMatchObject({ total: { waits: WAITS } })
    const { waits: _waits, ...without } = answer.total
    stub({ ...answer, total: without })
    await expect(row.call()).rejects.toEqual({ code: 'bad_answer', status: 200 })
  })
})

describe('an identifier is encoded once', () => {
  const IDS: [string, string][] = [
    ['plain', 'plain'],
    ['a.b', 'a.b'],
    ['x@y', 'x%40y'],
    ['p:q', 'p%3Aq'],
    ['100%', '100%25'],
    ['a.b@c:d%e', 'a.b%40c%3Ad%25e'],
    ['already%40encoded', 'already%2540encoded'],
    ['a/b', 'a%2Fb'],
    ['id@2030-01-01T00:00:00.000000000Z', 'id%402030-01-01T00%3A00%3A00.000000000Z'],
  ]
  const ROUTES = [
    ['account', '/admin/v1/accounts/', (id: string) => routes.account(id), accountDetail],
    ['call_detail', '/admin/v1/calls/', (id: string) => routes.call(id), callDetail],
    ['team_user', '/admin/v1/users/', (id: string) => routes.teamUser(id), USER],
    ['team_group', '/admin/v1/groups/', (id: string) => routes.teamGroup(id), GROUP],
    ['team_project', '/admin/v1/projects/', (id: string) => routes.teamProject(id), PROJECT],
    ['team_key', '/admin/v1/keys/', (id: string) => routes.teamKey(id), KEY],
    ['my_project', '/admin/v1/my/projects/', (id: string) => routes.myProject(id), MY_PROJECT],
    ['my_key', '/admin/v1/my/keys/', (id: string) => routes.myKey(id), MY_KEY],
    ['my_call', '/admin/v1/my/calls/', (id: string) => routes.myCall(id), MY_CALL],
  ] as const

  describe.each(ROUTES)('%s', (_name, prefix, call, answer) => {
    test.each(IDS)('%s is sent as %s', async (id, encoded) => {
      const seen = stub({ ...answer, ...('name' in answer && !('owner_id' in answer) ? { name: id } : { id }) })
      await call(id)
      expect(seen).toHaveLength(1)
      expect(seen[0].url).toBe(`${prefix}${encoded}`)
      expect(decodeURIComponent(seen[0].url.slice(prefix.length))).toBe(id)
      expect(seen[0].url).not.toContain('{')
    })
  })

  test('the id is one path segment whatever it holds: no extra slash, no query, no fragment', async () => {
    for (const id of ['../x', 'a?b=c', 'a#b', 'a b']) {
      const seen = stub({ ...accountDetail, id })
      await routes.account(id)
      const url = seen[0].url
      expect(url.slice('/admin/v1/accounts/'.length)).not.toMatch(/[/?# ]/)
      expect(decodeURIComponent(url.slice('/admin/v1/accounts/'.length))).toBe(id)
    }
  })
})

describe('an event identifier', () => {
  test('a valid one is sent as the one path segment, with no query', async () => {
    const seen = stub(eventDetail(EVENT_IDS.lock))
    await routes.event(EVENT_IDS.lock)
    expect(seen).toHaveLength(1)
    expect(seen[0].url).toBe(`/admin/v1/events/${EVENT_IDS.lock}`)
  })

  test.each(['', 'none', 'ev-x', `${EVENT_IDS.lock}/x`, `${EVENT_IDS.lock}?a=b`, EVENT_IDS.lock.toUpperCase()])('%j is refused before any request', async (id) => {
    const seen = stub(eventDetail(EVENT_IDS.lock))
    await expect(routes.event(id)).rejects.toMatchObject({ code: 'bad_request', status: 0 })
    expect(seen).toHaveLength(0)
  })

  test('an answer for another event is a bad answer', async () => {
    stub(eventDetail(EVENT_IDS.lock))
    await expect(routes.event(EVENT_IDS.rate)).rejects.toEqual({ code: 'bad_answer', status: 200 })
  })
})

describe('the windows of calls and calls_stats', () => {
  test('a window is sent as the contract names it, and nothing the route does not know', async () => {
    const seen = stub(ROWS.find((r) => r.id === 'calls')!.answer)
    await routes.calls({ start_time: '2030-01-01T00:00:00Z', end_time: '2030-01-02T00:00:00Z', limit: 10 })
    expect(seen[0].url).toBe('/admin/v1/calls?end_time=2030-01-02T00%3A00%3A00Z&limit=10&start_time=2030-01-01T00%3A00%3A00Z')
    const stats = stub(ROWS.find((r) => r.id === 'calls_stats')!.answer)
    await routes.callsStats({ period: 'last:7d' })
    expect(stats[0].url).toBe('/admin/v1/calls/stats?period=last%3A7d')
  })

  test('calls_stats takes no sort and no limit: they never reach the URL', async () => {
    const stats = stub(ROWS.find((r) => r.id === 'calls_stats')!.answer)
    await routes.callsStats(Object.assign({ period: 'last:7d' as const, dimension: 'account' as const }, { sort_by: 'start', limit: 5, offset: 3 }))
    expect(stats[0].url).toBe('/admin/v1/calls/stats?dimension=account&period=last%3A7d')
  })

  test('a window that the gateway would refuse never goes out', async () => {
    const seen = stub(ROWS.find((r) => r.id === 'calls_stats')!.answer)
    await expect(Promise.resolve().then(() => routes.callsStats({ period: 'last:24h', start_time: '2030-01-01T00:00:00Z' }))).rejects.toMatchObject({ code: 'bad_request' })
    expect(seen).toHaveLength(0)
  })
})

describe('an answer is only taken for the call that was made', () => {
  const WRITES = [
    ['create_account', () => routes.createAccount({ account: 'a', definition: {} })],
    ['update_account', () => routes.updateAccount({ account: 'a', patch: {} })],
    ['delete_account', () => routes.deleteAccount({ account: 'a' })],
  ] as const
  const { result: _result, ...NO_RESULT } = APPLIED
  const { reload: _reload, ...NO_RELOAD } = APPLIED
  const WRONG: [string, unknown][] = [
    ['another result', { ...APPLIED, result: 'noop' }],
    ['no result', NO_RESULT],
    ['no reload report', NO_RELOAD],
    ['another account', { ...APPLIED, account: 'b' }],
  ]

  test.each(WRITES.flatMap(([id, call]) => WRONG.map(([what, answer]) => [id, what, call, answer] as const)))('%s: a 200 with %s is a bad answer, which no page reads as applied', async (_id, _what, call, answer) => {
    stub(answer)
    await expect(call()).rejects.toEqual({ code: 'bad_answer', status: 200 })
  })

  test.each(WRITES)('%s: the applied answer of this account passes', async (_id, call) => {
    stub(APPLIED)
    await expect(call()).resolves.toEqual(APPLIED)
  })

  test.each([
    ['codex_login_status', () => routes.codexLoginStatus({ session: 's' })],
    ['codex_login_cancel', () => routes.cancelCodexLogin({ session: 's' })],
  ] as const)('%s: an answer for another session is a bad answer', async (_id, call) => {
    stub({ session: 'other', account: 'a', status: 'done' })
    await expect(call()).rejects.toEqual({ code: 'bad_answer', status: 200 })
    stub({ session: 's', account: 'a', status: 'pending' })
    await expect(call()).resolves.toMatchObject({ session: 's' })
  })

  const BAD = { code: 'bad_answer', status: 200 }
  test('reset_breaker: an answer for another account is a bad answer', async () => {
    const row = ROWS.find((r) => r.id === 'reset_breaker')!
    stub({ ...(row.answer as object), account: 'b' })
    await expect(row.call()).rejects.toEqual(BAD)
  })
  test.each(['team_user', 'change_user_role', 'reset_user_password', 'enable_user', 'disable_user', 'change_user_access', 'team_key', 'change_key_access', 'disable_key', 'my_key', 'narrow_my_key', 'disable_my_key', 'update_budget', 'delete_budget', 'reset_budget', 'update_my_budget', 'delete_my_budget', 'reset_my_budget'])('%s: an answer for another ID is a bad answer', async (id) => {
    const row = TEAM_ROWS.find((r) => r.id === id)!
    stub({ ...(row.answer as object), id: 'someone-else' })
    await expect(row.call()).rejects.toEqual(BAD)
  })
  test.each(['team_group', 'create_group', 'update_group', 'delete_group', 'team_project', 'create_project', 'update_project', 'delete_project', 'my_project'])('%s: an answer for another name is a bad answer', async (id) => {
    const row = TEAM_ROWS.find((r) => r.id === id)!
    stub({ ...(row.answer as object), name: 'something-else' })
    await expect(row.call()).rejects.toEqual(BAD)
  })
  test.each(['delete_group', 'delete_project', 'grant_project_member', 'revoke_project_member', 'disable_key', 'disable_my_key', 'delete_budget', 'delete_my_budget'])('%s: an answer that says something else happened is a bad answer', async (id) => {
    const row = TEAM_ROWS.find((r) => r.id === id)!
    stub({ ...(row.answer as object), result: 'noop' })
    await expect(row.call()).rejects.toEqual(BAD)
  })
  test('create_my_budget and both lists: a budget on another key, or a rule without its count, is a bad answer', async () => {
    stub({ ...MY_BUDGET, key_id: 'key_lin_ci' })
    await expect(TEAM_ROWS.find((r) => r.id === 'create_my_budget')!.call()).rejects.toEqual(BAD)
    stub({ ...BUDGETS, rules: [{ ...BUDGET, used: null }] })
    await expect(routes.budgets()).rejects.toEqual(BAD)
    stub({ ...MY_BUDGETS, shared: [{ ...MY_BUDGETS.shared[0], problem: 1 }] })
    await expect(routes.myBudgets()).rejects.toEqual(BAD)
  })
  test.each(['create_key', 'derive_key', 'rotate_key', 'create_my_key', 'derive_my_key', 'rotate_my_key'])('%s: a secret of another key, or one that is no gateway key, is a bad answer', async (id) => {
    const row = TEAM_ROWS.find((r) => r.id === id)!
    const answer = row.answer as { key: string; item: object }
    stub({ ...answer, key: 'gwa_example' })
    await expect(row.call()).rejects.toEqual(BAD)
    stub({ ...answer, item: { ...answer.item, id: 'other', name: 'other' } })
    await expect(row.call()).rejects.toEqual(BAD)
  })
})

describe('a 5xx that is not the gateway\'s own JSON says nothing about the write', () => {
  const calls = [
    ['create', () => routes.createAccount({ account: 'a', definition: {} })],
    ['update', () => routes.updateAccount({ account: 'a', patch: {} })],
    ['delete', () => routes.deleteAccount({ account: 'a' })],
  ] as const

  test.each(calls)('%s: a proxy page is unknown, while the gateway\'s own internal_error keeps its class', async (kind, call) => {
    vi.stubGlobal('fetch', async () => new Response('<html>bad gateway</html>', { status: 502 }))
    const page = await call().catch((e: unknown) => e)
    expect(page).toEqual({ code: 'http_502', status: 502 })
    expect(planWrite(kind, 'a', page).cls).toBe('U')
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ error: { code: 'internal_error', message: 'm' } }), { status: 500 }))
    expect(planWrite(kind, 'a', await call().catch((e: unknown) => e)).cls).toBe('V')
  })
})

describe('an account detail is only taken for the account asked for', () => {
  const OTHER = { ...accountDetail, id: 'b' }

  test('a cold read answered with another account is a bad answer', async () => {
    const seen = stub(OTHER)
    await expect(routes.account('a')).rejects.toEqual({ code: 'bad_answer', status: 200 })
    expect(seen).toHaveLength(1)
    stub({ ...accountDetail, id: 'a' })
    await expect(routes.account('a')).resolves.toMatchObject({ id: 'a' })
  })

  test('a refetch of a cached account that comes back as another account keeps the cached one and reports a bad answer', async () => {
    const client = new QueryClient()
    const read = () => client.fetchQuery({ queryKey: ['account', { id: 'a' }], queryFn: () => routes.account('a'), staleTime: 0 })
    stub({ ...accountDetail, id: 'a' })
    await expect(read()).resolves.toMatchObject({ id: 'a' })
    stub(OTHER)
    await expect(read()).rejects.toEqual({ code: 'bad_answer', status: 200 })
    expect(client.getQueryData<{ id: string }>(['account', { id: 'a' }])?.id).toBe('a')
    expect(client.getQueryState(['account', { id: 'a' }])?.error).toEqual({ code: 'bad_answer', status: 200 })
  })
})

describe('a body that ends after the cancel is no answer', () => {
  const ACCOUNTS_BODY = { snapshot_at: 's', discovery_storage: 'memory', accounts: [] }

  async function late(status: number, body: unknown) {
    vi.resetModules()
    const session = await import('./session')
    const http = await import('./http')
    const effects = { resets: 0, navs: 0 }
    session.setSessionEffects({ reset: () => effects.resets++, navigate: () => effects.navs++ })
    let release: () => void = () => undefined
    const gate = new Promise<void>((r) => (release = r))
    const signals: (AbortSignal | null | undefined)[] = []
    return {
      session,
      http,
      effects,
      signals,
      async held() {
        vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ presets: [] }), { status: 200 }))
        await http.routes.presets()
      },
      arm() {
        vi.stubGlobal('fetch', async (_url: string, init: RequestInit = {}) => {
          signals.push(init.signal)
          return Object.assign(new Response(null, { status }), { json: async () => {
            await gate
            return body
          },
        })
        })
      },
      release: () => release(),
    }
  }

  test('a 401 whose body is read after the cancel is superseded: the session stays, nothing resets or navigates; the signal is the caller\'s', async () => {
    const r = await late(401, { error: { code: 'unauthorized', message: 'm' } })
    await r.held()
    expect(r.session.sessionSnapshot().phase).toBe('in')
    r.arm()
    const abort = new AbortController()
    const read = r.http.routes.accounts({ signal: abort.signal })
    await vi.waitFor(() => expect(r.signals).toHaveLength(1))
    abort.abort()
    r.release()
    await expect(read).rejects.toSatisfy(r.session.isSuperseded)
    expect(r.signals[0]).toBe(abort.signal)
    expect(r.session.sessionSnapshot().phase).toBe('in')
    expect(r.effects).toEqual({ resets: 0, navs: 0 })
  })

  test('a 401 that arrived whole before the cancel still ends the session', async () => {
    const r = await late(401, { error: { code: 'unauthorized', message: 'm' } })
    await r.held()
    r.arm()
    r.release()
    const abort = new AbortController()
    await expect(r.http.routes.accounts({ signal: abort.signal })).rejects.toEqual({ code: 'unauthorized', status: 401 })
    abort.abort()
    expect(r.session.sessionSnapshot().phase).toBe('out')
    expect(r.effects).toEqual({ resets: 1, navs: 1 })
  })

  test('a 200 whose body is read after the cancel is superseded and confirms no session', async () => {
    const r = await late(200, ACCOUNTS_BODY)
    expect(r.session.sessionSnapshot()).toMatchObject({ phase: 'unknown', hasSession: false })
    r.arm()
    const abort = new AbortController()
    const read = r.http.routes.accounts({ signal: abort.signal })
    await vi.waitFor(() => expect(r.signals).toHaveLength(1))
    abort.abort()
    r.release()
    await expect(read).rejects.toSatisfy(r.session.isSuperseded)
    expect(r.signals[0]).toBe(abort.signal)
    expect(r.session.sessionSnapshot()).toMatchObject({ phase: 'unknown', hasSession: false })
  })
})

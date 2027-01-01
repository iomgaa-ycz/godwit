import assert from 'node:assert/strict'
import { after, beforeEach, test } from 'node:test'

import { ADMIN_REASON_CODES, Godwit, ResponseFormatError } from '../dist/index.js'
import { ROUTES } from '../dist/routes.js'
import { findOperation, methodName, OPERATIONS } from './contract.ts'
import { readJsonFiles, ROOT, secret, sendJson, serve } from './support.ts'

interface Case {
  request: { method: string; path: string }
  expect: { status: number; body: any }
}

const ANSWERS = new Map(
  readJsonFiles<Case>(`${ROOT}/api/admin/cases`)
    .filter(({ expect }) => expect.status === 200)
    .map(({ request, expect }) => [findOperation(request.method, request.path).operationId, expect.body]),
)

let body: unknown
const server = await serve({ after }, (response) => sendJson(response, body))
const { admin } = new Godwit({ baseUrl: server.url, adminToken: secret() })
beforeEach(() => void server.received.splice(0))

const any = (value: unknown): any => value

async function sent(operationId: keyof typeof ROUTES, call: () => Promise<unknown>): Promise<string> {
  body = ANSWERS.get(operationId)
  assert.ok(body, operationId)
  assert.deepEqual(await call(), body)
  const [request, ...others] = server.received.splice(0)
  assert.ok(request && others.length === 0)
  const { method, target } = request
  return [method, target.replace('/admin/v1', ''), request.body].filter(Boolean).join(' ')
}

test('names and ids become one escaped path segment', async () => {
  assert.equal(await sent('team_project', () => admin.teamProject('lab/eval')), 'GET /projects/lab%2Feval')
  assert.equal(await sent('my_project', () => admin.myProject('lab/eval')), 'GET /my/projects/lab%2Feval')
  assert.equal(await sent('my_project', () => admin.myProject('~alice')), 'GET /my/projects/~alice')
  assert.equal(await sent('team_project', () => admin.teamProject('评测 a?b#c%2F')), 'GET /projects/%E8%AF%84%E6%B5%8B%20a%3Fb%23c%252F')
  assert.equal(await sent('team_project', () => admin.teamProject('..')), 'GET /projects/%2E%2E')
  assert.equal(await sent('team_project', () => admin.teamProject('$&')), 'GET /projects/$&')
  assert.equal(await sent('team_group', () => admin.teamGroup('research')), 'GET /groups/research')
  assert.equal(await sent('team_user', () => admin.teamUser('usr_1')), 'GET /users/usr_1')
  assert.equal(await sent('team_key', () => admin.teamKey('key_1')), 'GET /keys/key_1')
  assert.equal(await sent('my_key', () => admin.myKey('key_1')), 'GET /my/keys/key_1')
  assert.equal(
    await sent('my_call', () => admin.myCall('17@2026-01-01T00:00:00Z')),
    'GET /my/calls/17@2026-01-01T00:00:00Z',
  )
})

test('an update leaves out undefined and sends null, zero and empty values', async () => {
  assert.equal(
    await sent('update_project', () =>
      admin.updateProject('lab/eval', { policy: null, deadline: undefined, models: ['m'], accounts: null, queue_limit: 0 }),
    ),
    'POST /projects/update {"name":"lab/eval","policy":null,"models":["m"],"accounts":null,"queue_limit":0}',
  )
  assert.equal(
    await sent('update_group', () =>
      admin.updateGroup('research', { new_name: 'science', description: '', source_access: undefined, members: [] }),
    ),
    'POST /groups/update {"name":"research","new_name":"science","description":"","members":[]}',
  )
  assert.equal(
    await sent('change_user_access', () =>
      admin.changeUserAccess('usr_1', {
        extra_sources: null,
        restrict_sources: { source_tags: ['standard'] },
        extra_models: undefined,
        restrict_models: { all: false, models: [] },
      }),
    ),
    'POST /users/access {"id":"usr_1","extra_sources":null,"restrict_sources":{"source_tags":["standard"]},"restrict_models":{"all":false,"models":[]}}',
  )
})

test('a new group or project needs only a name', async () => {
  assert.equal(await sent('create_group', () => admin.createGroup('night')), 'POST /groups/create {"name":"night"}')
  assert.equal(
    await sent('create_project', () => admin.createProject('night', { policy: undefined, deadline: 'none' })),
    'POST /projects/create {"name":"night","deadline":"none"}',
  )
})

test('members, users and keys are named in the body', async () => {
  const member = '{"user_id":"usr_1","project":"lab/eval"}'
  for (const [operation, call, expected] of [
    ['grant_project_member', () => admin.grantProjectMember('usr_1', 'lab/eval'), `/projects/members/grant ${member}`],
    ['revoke_project_member', () => admin.revokeProjectMember('usr_1', 'lab/eval'), `/projects/members/revoke ${member}`],
    ['delete_group', () => admin.deleteGroup('night'), '/groups/delete {"name":"night"}'],
    ['delete_project', () => admin.deleteProject('lab/eval'), '/projects/delete {"name":"lab/eval"}'],
    ['disable_user', () => admin.disableUser('usr_1'), '/users/disable {"id":"usr_1"}'],
    ['disable_key', () => admin.disableKey('key_1'), '/keys/disable {"id":"key_1"}'],
    ['disable_my_key', () => admin.disableMyKey('key_1'), '/my/keys/disable {"id":"key_1"}'],
  ] as const) {
    assert.equal(await sent(operation, call), `POST ${expected}`)
  }
})

test('filters reach the query', async () => {
  assert.equal(
    await sent('team_keys', () => admin.teamKeys({ owner: 'usr_1', include_archived: true })),
    'GET /keys?include_archived=true&owner=usr_1',
  )
  assert.equal(await sent('my_keys', () => admin.myKeys({ include_archived: false })), 'GET /my/keys?include_archived=false')
  assert.equal(
    await sent('my_calls', () => admin.myCalls({ project: 'lab/eval', segment: 'running', stream: true, limit: 5 })),
    'GET /my/calls?limit=5&project=lab%2Feval&segment=running&stream=true',
  )
  assert.equal(
    await sent('my_calls_stats', () => admin.myCallsStats({ period: 'last:24h', dimension: 'project' })),
    'GET /my/calls/stats?dimension=project&period=last%3A24h',
  )
})

test('wrong arguments are refused before anything is sent', async () => {
  for (const call of [
    () => admin.teamUser(''),
    () => admin.teamProject('a\ud800b'),
    () => admin.myProject(any(undefined)),
    () => admin.disableUser(''),
    () => admin.disableKey(any(7)),
    () => admin.disableMyKey(''),
    () => admin.deleteGroup(''),
    () => admin.deleteProject('a\ud800b'),
    () => admin.createGroup(''),
    () => admin.createProject('night', any(null)),
    () => admin.createProject('night', any({ name: 'day' })),
    () => admin.grantProjectMember('', 'eval'),
    () => admin.revokeProjectMember('usr_1', ''),
    () => admin.updateGroup('research', {}),
    () => admin.updateGroup('research', any({ name: 'science' })),
    () => admin.updateGroup('research', any('science')),
    () => admin.updateProject('eval', { policy: undefined }),
    () => admin.updateProject('eval', any(undefined)),
    () => admin.updateProject('eval', { max_concurrency: NaN }),
    () => admin.changeUserAccess('', { extra_models: null }),
    () => admin.changeUserAccess('usr_1', {}),
    () => admin.changeUserAccess('usr_1', any({ id: 'usr_2', extra_models: null })),
    () => admin.teamKeys(any({ project: 'eval' })),
    () => admin.myCalls(any({ account: 'main' })),
    () => admin.myCalls(any({ pricing_status: 'priced' })),
    () => admin.myCallsStats(any({ while_full: 'main' })),
  ]) {
    await assert.rejects(call, TypeError, String(call))
  }
  assert.equal(server.received.length, 0)
})

test('unknown fields and enum values pass, missing and mistyped fields do not', async () => {
  const project = ANSWERS.get('team_project')
  body = { ...project, origin: 'plugin', invented: { deep: [1] } }
  assert.deepEqual(await admin.teamProject('shared'), body)
  body = { ...ANSWERS.get('disable_key'), result: 'scheduled' }
  assert.deepEqual(await admin.disableKey('key_1'), body)
  const { origin: _, ...missing } = project
  for (const wrong of [missing, { ...project, members: {} }, { ...project, members: [{}] }, []]) {
    body = wrong
    await assert.rejects(admin.teamProject('shared'), ResponseFormatError)
  }
})

test('prices and costs keep unknown sources and refuse mistyped amounts', async () => {
  const pricing = ANSWERS.get('pricing')
  const [model] = pricing.models
  body = { ...pricing, display_rate_source: 'oracle', models: [{ ...model, list_price: null, invented: 1 }] }
  assert.deepEqual(await admin.pricing(), body)
  const [override] = pricing.overrides
  body = { ...pricing, overrides: [{ ...override, problem: 'unknown_currency' }], account_rates: [] }
  assert.deepEqual(await admin.pricing(), body)
  body = { ...pricing, overrides: null }
  assert.equal((await admin.pricing()).overrides, null)
  const { price_version: _, ...missing } = pricing
  const mistyped = { ...model, list_price: { ...model.list_price, input: '1' } }
  for (const wrong of [missing, { ...pricing, currency: null }, { ...pricing, models: [mistyped] }, { ...pricing, overrides: [{}] }, { ...pricing, account_rates: null }]) {
    body = wrong
    await assert.rejects(admin.pricing(), ResponseFormatError)
  }
  const calls = ANSWERS.get('my_calls')
  body = { ...calls, rows: [{ ...calls.rows[0], cost_micros: 5, list_cost_micros: 7 }] }
  assert.deepEqual(await admin.myCalls(), body)
  body = { ...calls, rows: [{ ...calls.rows[0], list_cost_micros: 0.5 }] }
  await assert.rejects(admin.myCalls(), ResponseFormatError)
})

test('budgets keep the token weights as text and refuse numbers', async () => {
  for (const [operation, call] of [
    ['budgets', () => admin.budgets()],
    ['my_budgets', () => admin.myBudgets()],
  ] as const) {
    const answer = ANSWERS.get(operation)
    assert.ok(answer)
    body = { ...answer, token_weights: { ...answer.token_weights, cache_write: '1.25' }, unpriced: 'ask', invented: 1 }
    assert.deepEqual(await call(), body)
    assert.equal(typeof (await call()).token_weights.cache_write, 'string')
    const { token_weights: _, ...missing } = answer
    for (const wrong of [missing, { ...answer, token_weights: { ...answer.token_weights, cache_write: 1.25 } }]) {
      body = wrong
      await assert.rejects(call(), ResponseFormatError)
    }
  }
})

test('operations that only a browser may use have no method', () => {
  const browserOnly = OPERATIONS.filter((operation) => operation['x-browser-only'])
  assert.equal(browserOnly.length, 29)
  for (const operation of browserOnly) assert.ok(!(methodName(operation) in admin), operation.operationId)
  const methods = Object.getOwnPropertyNames(Object.getPrototypeOf(admin))
  assert.deepEqual(methods.filter((name) => /pric|live/i.test(name)), ['pricing'])
  for (const code of ['revision_conflict', 'price_not_convertible', 'too_many_overrides', 'live_streams_full', 'live_unavailable']) {
    assert.ok(!(ADMIN_REASON_CODES as readonly string[]).includes(code), code)
  }
})

// @vitest-environment node
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, expect, test, vi } from 'vitest'
import { backend, routes, routeTable } from './http'
import { errorCode } from './pure'

interface Operation {
  id: string
  method: string
  path: string
  browserOnly: boolean
}

/** Reads (operationId, method, path, x-browser-only) out of an OpenAPI text by indentation; each flag belongs to the operation it sits in. */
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

const ORDINARY: Record<string, [string, string]> = {
  accounts: ['GET', '/admin/v1/accounts'],
  counters: ['GET', '/admin/v1/counters'],
  presets: ['GET', '/admin/v1/presets'],
  clear_cooldown: ['POST', '/admin/v1/accounts/clear-cooldown'],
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
  revoke_my_token: ['POST', '/admin/v1/my/tokens/revoke'],
}
const BROWSER: Record<string, [string, string]> = {
  bootstrap: ['POST', '/admin/v1/bootstrap'],
  sign_in: ['POST', '/admin/v1/sign-in'],
  sign_out: ['POST', '/admin/v1/sign-out'],
  change_my_password: ['POST', '/admin/v1/my/password'],
  create_my_token: ['POST', '/admin/v1/my/tokens'],
}

test('the parser attributes each flag to its own operation (inline counter-examples)', () => {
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

test('the exported route table lists exactly the operations this console calls', () => {
  const expected = {
    ...Object.fromEntries(Object.entries(ORDINARY).map(([id, [method, path]]) => [id, { method, path }])),
    ...Object.fromEntries(Object.entries(BROWSER).map(([id, [method, path]]) => [id, { method, path, browserOnly: true }])),
  }
  const NEW_ROUTES = ['status', 'config', 'plugins', 'capabilities', 'account', 'calls', 'calls_stats', 'call_detail', 'events', 'event_detail', 'my_tokens']
  const TEAM = /^(team|my)_(users?|groups?|projects?|keys?|sources|calls?|calls_stats)$|^(create|change|reset|enable|disable|update|delete|grant|revoke|derive|rotate|narrow)_(my_)?(user|user_role|user_password|user_access|group|project|project_member|key|key_access)$/
  expect(Object.fromEntries(Object.entries(routeTable).filter(([id]) => id in expected))).toEqual(expected)
  expect(Object.keys(routeTable).filter((id) => !(id in expected) && !TEAM.test(id)).sort()).toEqual([...NEW_ROUTES].sort())
  expect(Object.keys(routeTable).filter((id) => TEAM.test(id))).toHaveLength(40)
})

test('the contract still holds every route this console calls, with the same method and path', () => {
  const ops = parseOperations(readFileSync(join(process.cwd(), '..', 'api/admin/openapi.yaml'), 'utf8'))
  for (const [id, route] of Object.entries(routeTable)) expect(ops.find((o) => o.id === id), id).toEqual({ id, method: route.method, path: route.path, browserOnly: 'browserOnly' in route })
})

interface Seen {
  url: string
  init: RequestInit
}
const BODIES: Record<string, unknown> = {
  '/admin/v1/sign-in': { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false },
  '/admin/v1/bootstrap': { result: 'initialized', actor: { id: 'usr_1', username: 'root', role: 'admin' } },
  '/admin/v1/my/password': { result: 'password_changed' },
  '/admin/v1/my/tokens': { token: 'gwa_example', item: { id: 'tok_1', prefix: 'gwa_fixture1', name: 'ci', permissions: ['gateway.read'], created_at: '2030-01-01T00:00:00Z', expires_at: null, status: 'active' } },
  '/admin/v1/my/tokens/revoke': { id: 'tok_1', result: 'revoked' },
  '/admin/v1/sign-out': { result: 'signed_out' },
  '/admin/v1/accounts/create': { account: 'a', result: 'applied', reload: { results: [], watch_errors: [] } },
  '/admin/v1/accounts/update': { account: 'a', result: 'applied', reload: { results: [], watch_errors: [] } },
  '/admin/v1/accounts': { snapshot_at: '2030-01-01T00:00:00.000000000Z', discovery_storage: 'memory', accounts: [] },
  '/admin/v1/counters': { counters: [] },
  '/admin/v1/presets': { presets: [] },
  '/admin/v1/capabilities': { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] },
  '/admin/v1/accounts/clear-cooldown': { account: 'a', cleared: { account_cooldown: false, model_cooldowns: 0 }, remaining: { credential_locked: false, breaker: 'closed', breaker_open_until: null } },
  '/admin/v1/accounts/restore': { account: 'a', result: 'restored', quota: null },
  '/admin/v1/accounts/refresh-models': { account: 'a', result: 'succeeded', discovery: { models: ['m'], fetched_at: '2030-01-01T00:00:00.000000000Z', attempted_at: '2030-01-01T00:00:00.000000000Z', last_error: null, last_error_status: null } },
  '/admin/v1/reload': { results: [], watch_errors: [] },
  '/admin/v1/accounts/delete': { account: 'a', result: 'applied', reload: { results: [], watch_errors: [] } },
  '/admin/v1/codex/login/start': { session: 's', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2030-01-01T00:00:00.000000000Z' },
  '/admin/v1/codex/login/relogin': { session: 's', verification_url: 'https://auth.example.com/device', user_code: 'ABCD-1234', expires_at: '2030-01-01T00:00:00.000000000Z' },
  '/admin/v1/codex/login/status': { session: 's', account: 'a', status: 'pending' },
  '/admin/v1/codex/login/cancel': { session: 's', account: 'a', status: 'cancelled' },
}
function stubFetch(answer: (url: string) => Response = (url) => new Response(JSON.stringify(BODIES[url] ?? { accounts: [], counters: [], presets: [], results: [], account: 'a' }), { status: 200 })): Seen[] {
  const seen: Seen[] = []
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    seen.push({ url, init })
    return answer(url)
  })
  return seen
}
afterEach(() => vi.unstubAllGlobals())

const REQUESTS: [string, () => Promise<unknown>, unknown?][] = [
  ['accounts', () => routes.accounts()],
  ['counters', () => routes.counters()],
  ['presets', () => routes.presets()],
  ['clear_cooldown', () => routes.clearCooldown({ account: 'a' }), { account: 'a' }],
  ['restore', () => routes.restore({ account: 'a' }), { account: 'a' }],
  ['refresh_models', () => routes.refreshModels({ account: 'a' }), { account: 'a' }],
  ['reload', () => routes.reload()],
  ['create_account', () => routes.createAccount({ account: 'a', definition: {} }), { account: 'a', definition: {} }],
  ['update_account', () => routes.updateAccount({ account: 'a', patch: {} }), { account: 'a', patch: {} }],
  ['delete_account', () => routes.deleteAccount({ account: 'a' }), { account: 'a' }],
  ['codex_login_start', () => routes.startCodexLogin({ account: 'a', models: [] }), { account: 'a', models: [] }],
  ['codex_login_relogin', () => routes.startCodexRelogin({ account: 'a' }), { account: 'a' }],
  ['codex_login_status', () => routes.codexLoginStatus({ session: 's' }), { session: 's' }],
  ['codex_login_cancel', () => routes.cancelCodexLogin({ session: 's' }), { session: 's' }],
  ['revoke_my_token', () => routes.revokeMyToken({ id: 'tok_1' }), { id: 'tok_1' }],
  ['bootstrap', () => backend.bootstrap({ bootstrap_token: 'c', username: 'root', password: ' p ' }), { bootstrap_token: 'c', username: 'root', password: ' p ' }],
  ['change_my_password', () => backend.changeMyPassword({ current_password: ' a ', new_password: ' b ' }), { current_password: ' a ', new_password: ' b ' }],
  ['create_my_token', () => routes.createMyToken({ name: 'ci' }), { name: 'ci' }],
  ['sign_in', () => backend.signIn({ username: 'root', password: '  key with spaces ' }), { username: 'root', password: '  key with spaces ' }],
  ['sign_out', () => backend.signOut()],
]

test.each(REQUESTS)('request shape of %s: method, path, same-origin cookies, JSON headers, no handwritten credentials', async (id, call, body) => {
  const seen = stubFetch()
  await call()
  const [method, path] = ORDINARY[id] ?? BROWSER[id]
  expect(seen).toHaveLength(1)
  const { url, init } = seen[0]
  expect(url).toBe(path)
  expect(url).not.toContain('?')
  expect(init.method ?? 'GET').toBe(method)
  expect(init.credentials).toBe('same-origin')
  const headers = Object.fromEntries(Object.entries(init.headers as Record<string, string>).map(([k, v]) => [k.toLowerCase(), v]))
  expect(headers.accept).toBe('application/json')
  if (method === 'POST') expect(headers['content-type']).toBe('application/json')
  for (const forbidden of ['authorization', 'x-godwit-admin-secret', 'cookie']) expect(headers[forbidden]).toBeUndefined()
  if (body === undefined) expect(init.body).toBeUndefined()
  else expect(init.body).toBe(JSON.stringify(body))
})

test('refresh_models projects the typed answer and passes 404 and 400 reason codes through', async () => {
  const answer = {
    account: 'a',
    result: 'succeeded',
    discovery: { models: ['m'], fetched_at: '2030-01-01T00:00:00.000000000Z', attempted_at: '2030-01-01T00:00:00.000000000Z', last_error: null, last_error_status: null },
  }
  stubFetch(() => new Response(JSON.stringify(answer), { status: 200 }))
  await expect(routes.refreshModels({ account: 'a' })).resolves.toEqual(answer)
  for (const [status, code] of [[404, 'account_not_found'], [400, 'bad_request']] as const) {
    stubFetch(() => new Response(JSON.stringify({ error: { code, message: 'm' } }), { status }))
    await expect(routes.refreshModels({ account: 'a' })).rejects.toEqual({ code, status })
  }
})

const JSON_ERROR = (code: string, status: number) => () => new Response(JSON.stringify({ error: { code, message: 'm' } }), { status })
test.each([
  ['400 bad_request', JSON_ERROR('bad_request', 400), { code: 'bad_request', status: 400 }],
  ['401 unauthorized', JSON_ERROR('unauthorized', 401), { code: 'unauthorized', status: 401 }],
  ['401 without a JSON body', () => new Response('<html>', { status: 401 }), { code: 'http_401', status: 401 }],
  ['403 cross_origin', JSON_ERROR('cross_origin', 403), { code: 'cross_origin', status: 403 }],
  ['403 remote_disabled', JSON_ERROR('remote_disabled', 403), { code: 'remote_disabled', status: 403 }],
  ['403 insecure_transport', JSON_ERROR('insecure_transport', 403), { code: 'insecure_transport', status: 403 }],
  ['403 banned', JSON_ERROR('banned', 403), { code: 'banned', status: 403 }],
  ['404 not_found', JSON_ERROR('not_found', 404), { code: 'not_found', status: 404 }],
  ['405 method_not_allowed', JSON_ERROR('method_not_allowed', 405), { code: 'method_not_allowed', status: 405 }],
  ['500 internal_error', JSON_ERROR('internal_error', 500), { code: 'internal_error', status: 500 }],
  ['503 proxy page', () => new Response('<html>', { status: 503 }), { code: 'http_503', status: 503 }],
])('a failed answer is {code, status}: %s', async (_name, answer, expected) => {
  stubFetch(answer)
  const error = await routes.presets().catch((e: unknown) => e)
  expect(error).toEqual(expected)
  expect(errorCode(error)).toBe(expected.code)
})

test('a fetch that throws is a network_error with status 0', async () => {
  vi.stubGlobal('fetch', async () => {
    throw new TypeError('offline')
  })
  await expect(routes.counters()).rejects.toEqual({ code: 'network_error', status: 0 })
})

test('sign-in sends the password as typed and rejects an answer that is not signed_in; sign-out accepts only a 200 signed_out', async () => {
  stubFetch(() => new Response(JSON.stringify({ result: 'nope', expires_at: 'x' }), { status: 200 }))
  await expect(backend.signIn({ username: 'root', password: 'k' })).rejects.toMatchObject({ code: 'bad_answer' })
  stubFetch(() => new Response(JSON.stringify({ result: 'signed_out' }), { status: 202 }))
  await expect(backend.signOut()).rejects.toMatchObject({ code: 'bad_answer' })
  stubFetch(JSON_ERROR('cross_origin', 403))
  await expect(backend.signOut()).rejects.toEqual({ code: 'cross_origin', status: 403 })
})

const SRC = join(process.cwd(), 'src')
function sources(dir = SRC): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === 'generated' ? [] : sources(path)
    return /\.(ts|tsx)$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : []
  })
}
const rel = (path: string) => path.slice(SRC.length + 1)
const live = () => sources().filter((p) => !rel(p).startsWith('mock/'))

test('http.ts is the only source file that sends requests to /admin/v1', () => {
  const offenders = live().filter((p) => rel(p) !== 'data/http.ts' && /\bfetch\(|XMLHttpRequest|\/admin\/v1/.test(readFileSync(p, 'utf8')))
  expect(offenders.map(rel)).toEqual([])
  expect(readFileSync(join(SRC, 'data/http.ts'), 'utf8').match(/\bfetch\(/g)).toHaveLength(1)
})

test('no timer is driven by the session length, and the front end never touches a credential', () => {
  for (const path of live()) {
    const text = readFileSync(path, 'utf8')
    for (const line of text.split('\n').filter((l) => /expires_at/.test(l))) expect(line, rel(path)).not.toMatch(/setTimeout|setInterval|Date\.now|new Date/)
    expect(text, rel(path)).not.toMatch(/document\.cookie|x-godwit-admin-secret/i)
    // `pages/my/connect.tsx` formats a copyable cURL example with a literal placeholder, never a live request header.
    const authText = rel(path) === 'pages/my/connect.tsx' ? text.replace('`Authorization: Bearer ${KEY_HOLDER}`', '') : text
    expect(authText, rel(path)).not.toMatch(/authorization/i)
    if (/^(data|app\/session|pages\/sign-in|components\/shell)/.test(rel(path))) expect(text, rel(path)).not.toMatch(/localStorage|sessionStorage|console\.\w+/)
  }
  for (const name of ['data/session.ts', 'app/session.ts']) expect(readFileSync(join(SRC, name), 'utf8')).not.toMatch(/setTimeout|setInterval/)
})

test('sign-in succeeds only on a 200 signed_in answer', async () => {
  const signedIn = JSON.stringify({ result: 'signed_in', expires_at: '2030-01-01T00:00:00Z', must_change_password: false })
  for (const status of [201, 202, 203]) {
    stubFetch(() => new Response(signedIn, { status }))
    await expect(backend.signIn({ username: 'root', password: 'k' }), String(status)).rejects.toEqual({ code: 'bad_answer', status })
  }
  stubFetch(() => new Response(signedIn, { status: 200 }))
  await expect(backend.signIn({ username: 'root', password: 'k' })).resolves.toBeUndefined()
})

test('a refusal that says how long to wait carries the seconds; a date or nonsense in the header says nothing', async () => {
  for (const [header, wait] of [['1800', { retry_after_s: 1800 }], [' 5 ', { retry_after_s: 5 }], ['Wed, 21 Oct 2030 07:28:00 GMT', {}], ['-1', {}], ['', {}]] as const) {
    stubFetch(() => new Response(JSON.stringify({ error: { code: 'banned', message: 'm' } }), { status: 403, headers: { 'Retry-After': header } }))
    await expect(backend.signIn({ username: 'root', password: 'k' }), header).rejects.toEqual({ code: 'banned', status: 403, ...wait })
  }
})

test('set-up, a password change and the token writes accept only the answer to what they asked', async () => {
  const token = BODIES['/admin/v1/my/tokens'] as { token: string; item: { name: string } }
  const wrong: [() => Promise<unknown>, unknown][] = [
    [() => backend.bootstrap({ bootstrap_token: 'c', username: 'root', password: 'p' }), { result: 'nope', actor: {} }],
    [() => backend.changeMyPassword({ current_password: 'a', new_password: 'b' }), { result: 'nope' }],
    [() => backend.signIn({ username: 'root', password: 'k' }), { result: 'signed_in', expires_at: '2030-01-01T00:00:00Z' }],
    [() => routes.createMyToken({ name: 'other' }), token],
    [() => routes.createMyToken({ name: 'ci' }), { ...token, token: 'gwk_example' }],
    [() => routes.revokeMyToken({ id: 'tok_2' }), { id: 'tok_1', result: 'revoked' }],
  ]
  for (const [call, answer] of wrong) {
    stubFetch(() => new Response(JSON.stringify(answer), { status: 200 }))
    await expect(call(), JSON.stringify(answer)).rejects.toEqual({ code: 'bad_answer', status: 200 })
  }
})

test('a 200 that is not JSON is a bad answer, for a read, a write and the sign-in', async () => {
  stubFetch(() => new Response('<html>proxy</html>', { status: 200 }))
  for (const call of [() => routes.presets(), () => routes.reload(), () => backend.signIn({ username: 'root', password: 'k' }), () => backend.probeSession()]) await expect(call()).rejects.toEqual({ code: 'bad_answer', status: 200 })
})

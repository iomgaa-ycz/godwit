import assert from 'node:assert/strict'
import { after, beforeEach, test } from 'node:test'

import { Ajv2020, type ValidateFunction } from 'ajv/dist/2020.js'

import { ADMIN_REASON_CODES, AdminError, Godwit } from '../dist/index.js'
import { type Route, ROUTES } from '../dist/routes.js'
import { type ContractOperation, DOCUMENT, findOperation, methodName, SDK_OPERATIONS } from './contract.ts'
import { type Received, readJsonFiles, ROOT, secret, sendJson, serve, sharedName } from './support.ts'

interface Case {
  id: string
  browser_only?: boolean
  request: { method: string; path: string; body: Record<string, any> | null; secret: boolean }
  expect: { status: number; body: any; headers?: Record<string, string[]> }
}

const ALL_CASES = readJsonFiles<Case>(`${ROOT}/api/admin/cases`)
const CASES = ALL_CASES.filter(
  (item) => !item.browser_only && !findOperation(item.request.method, item.request.path)['x-browser-only'],
)

const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/
const ajv = new Ajv2020({ strict: true, strictTypes: false, strictRequired: false, allErrors: true })
ajv.addFormat('date-time', (value: string) => RFC3339.test(value) && !Number.isNaN(Date.parse(value)))
ajv.addVocabulary(['components'])
ajv.addSchema({ $id: 'contract:', components: DOCUMENT.components })

const validators = new Map<string, ValidateFunction>()

function validator(operation: ContractOperation, status: number): ValidateFunction {
  const key = `${operation.operationId} ${status}`
  const known = validators.get(key)
  if (known !== undefined) return known
  const declared = operation.responses[status]
  const response = declared?.$ref ? DOCUMENT.components.responses[declared.$ref.split('/').at(-1) ?? ''] : declared
  const schema = response?.content?.['application/json'].schema
  assert.ok(schema, `the contract declares no answer for ${key}`)
  const compiled = ajv.compile(JSON.parse(JSON.stringify(schema).replaceAll('"#/', '"contract:#/')))
  validators.set(key, compiled)
  return compiled
}

function assertValid(validate: ValidateFunction, value: unknown): void {
  assert.ok(validate(value), JSON.stringify(validate.errors))
}

/** A query value as a caller writes it. */
function filterValue(value: string): string | number | boolean {
  if (value === 'true' || value === 'false') return value === 'true'
  return /^\d+$/.test(value) ? Number(value) : value
}

/** The arguments a caller writes to make this request. */
function callArguments(operation: ContractOperation, { path, body }: Case['request']): unknown[] {
  const url = new URL(path, 'http://gateway')
  if (operation.path.includes('{')) return [decodeURIComponent(url.pathname.split('/').at(-1) ?? '')]
  if (operation.parameters?.length) {
    return [Object.fromEntries([...url.searchParams].map(([name, value]) => [name, filterValue(value)]))]
  }
  switch (operation.operationId) {
    case 'create_account':
      return [body?.['account'], body?.['definition'], { preset: body?.['preset'] }]
    case 'update_account':
      return [body?.['account'], body?.['patch']]
    case 'codex_login_start': {
      const { account, ...login } = body ?? {}
      return [account, login]
    }
    case 'change_user_access': {
      const { id, ...changes } = body ?? {}
      return [id, changes]
    }
    case 'create_group':
    case 'update_group':
    case 'create_project':
    case 'update_project': {
      const { name, ...settings } = body ?? {}
      return [name, settings]
    }
    case 'grant_project_member':
    case 'revoke_project_member':
      return [body?.['user_id'], body?.['project']]
    default:
      return body === null ? [] : Object.values(body)
  }
}

const apiKey = secret()
const adminToken = secret()
let answer: Case['expect']

const server = await serve({ after }, (response) => sendJson(response, answer.body, answer.status, answer.headers))
const client = new Godwit({
  baseUrl: server.url,
  apiKey,
  adminToken,
  project: 'eval',
  policy: 'online',
  deadlineSeconds: 9,
})
beforeEach(() => void server.received.splice(0))

function assertSent(sent: Received | undefined, expected: Case['request']): void {
  assert.equal(server.received.length, 1)
  assert.ok(sent)
  assert.equal(sent.method, expected.method)
  assert.equal(sent.target, expected.path)
  assert.equal(sent.headers.authorization, `Bearer ${adminToken}`)
  assert.ok(!sent.rawHeaders.join('\n').includes(apiKey))
  const unwanted = /^(?:x-godwit-.*|origin|sec-fetch-site|cookie)$/
  assert.deepEqual(Object.keys(sent.headers).filter((name) => unwanted.test(name)), [])
  if (expected.body === null) assert.equal(sent.body, '')
  else assert.deepEqual(JSON.parse(sent.body), expected.body)
}

const DERIVED: Record<string, (body: any) => Record<string, unknown>> = {
  restore: (body) => ({ restored: body.result === 'restored' }),
  revoke_my_token: (body) => ({ revoked: body.result === 'revoked' }),
  reload: (body) => ({
    ok: body.watch_errors.length === 0 && body.results.every((source: any) => source.result === 'applied'),
    skipped: body.results.filter((source: any) => source.result === 'skipped'),
  }),
  codex_login_status: (body) => ({ terminal: !['pending', 'writing'].includes(body.status) }),
  codex_login_cancel: (body) => ({ terminal: !['pending', 'writing'].includes(body.status) }),
}

function assertDerived(operationId: string, result: any): void {
  for (const [name, value] of Object.entries(DERIVED[operationId]?.(result) ?? {})) {
    assert.deepEqual(result[name], value, name)
  }
  if (/^(?:create|update|delete)_account$/.test(operationId)) assertDerived('reload', result.reload)
}

for (const item of CASES) {
  test(sharedName('case', item.id), async () => {
    answer = item.expect
    const operation = findOperation(item.request.method, item.request.path)
    const validate = validator(operation, item.expect.status)
    assertValid(validate, item.expect.body)
    assert.equal(item.request.secret, true)

    const admin = client.admin as unknown as Record<string, (...args: unknown[]) => Promise<any>>
    const call = admin[methodName(operation)]?.(...callArguments(operation, item.request))
    assert.ok(call, `client.admin has no ${methodName(operation)}`)
    if (item.expect.status < 300) {
      const result = await call
      assert.deepEqual(result, item.expect.body)
      assertValid(validate, result)
      assertDerived(operation.operationId, result)
    } else {
      await assert.rejects(call, (error) => {
        assert.ok(error instanceof AdminError)
        assert.equal(Object.getPrototypeOf(error), AdminError.prototype)
        assert.equal(error.statusCode, item.expect.status)
        assert.equal(error.code, item.expect.body.error.code)
        assert.deepEqual(JSON.parse(error.bodyText), item.expect.body)
        return true
      })
    }
    assertSent(server.received[0], item.request)
  })
}

test('the cases are unique and cover every operation', () => {
  assert.equal(new Set(CASES.map(({ id }) => id)).size, CASES.length)
  assert.deepEqual(
    new Set(CASES.map(({ request }) => findOperation(request.method, request.path).operationId)),
    new Set(SDK_OPERATIONS.map(({ operationId }) => operationId)),
  )
})

test('the schema validation can fail', () => {
  const item = CASES.find(({ id, expect }) => expect.status === 200 && id.startsWith('accounts'))
  assert.ok(item)
  const validate = validator(findOperation(item.request.method, item.request.path), 200)
  assert.equal(validate({ ...item.expect.body, invented: 1 }), false)
  assert.equal(validate({ ...item.expect.body, snapshot_at: 'yesterday' }), false)
})

test('the routes, filters and reason codes are those of the contract', () => {
  assert.deepEqual(
    Object.entries<Route>(ROUTES)
      .map(([id, { method, path, query = [] }]) => ({ id, method, path, query: query.toSorted() }))
      .toSorted((left, right) => left.id.localeCompare(right.id)),
    SDK_OPERATIONS.map(({ operationId: id, method, path, parameters = [] }) => ({
      id,
      method,
      path,
      query: parameters
        .filter((parameter) => parameter.in === 'query')
        .map(({ name }) => name)
        .toSorted(),
    })).toSorted((left, right) => left.id.localeCompare(right.id)),
  )
  const codes = new Set(SDK_OPERATIONS.flatMap((operation) => operation['x-reason-codes']))
  assert.deepEqual([...ADMIN_REASON_CODES], [...codes].toSorted())
})

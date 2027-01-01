import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import { after, test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'

import { AdminError, AuthenticationError, Godwit, ModelNotFoundError, RequestRejectedError } from '../dist/index.js'
import { CHAT, ROOT, secret, sendJson, serve } from './support.ts'

const SYSTEM_ONE = {
  model: 'jev-1.14.0',
  answers: { positive: { type: 'noul', noul: 0.98 } },
  usage: { input_tokens: 292, output_tokens: 20 },
}

const PRICE = { currency: 'USD', input: 3, output: 5, cache_read: 1, cache_write: 4 }

const callerKey = secret()
const upstreamKey = secret()
const upstream = await serve({ after }, (response, request) => {
  const systemOne = request.target.endsWith('/systemone')
  sendJson(response, systemOne ? SYSTEM_ONE : CHAT, 200, { 'X-Request-Id': 'upstream-1' })
})

function account(adapter: string, alias: string, base_url: string): string {
  const models = [{ name: 'upstream-model', alias }]
  return JSON.stringify({ adapter, models, credential: upstreamKey, settings: { base_url } })
}

async function startGateway(): Promise<{ url: string; bootstrapToken: string }> {
  const home = mkdtempSync(join(tmpdir(), 'godwit-js-gateway-'))
  const log: string[] = []
  const cleanup: (() => unknown)[] = [() => rmSync(home, { recursive: true, force: true })]
  after(async () => {
    for (const step of cleanup.toReversed()) await step()
  })
  for (const name of ['accounts', 'admin', 'state', 'ledger', 'discovery', 'pricing']) mkdirSync(join(home, name), { mode: 0o700 })
  writeFileSync(join(home, 'accounts/main.json'), account('openai-compat', 'model-a', `${upstream.url}/v1`), { mode: 0o600 })
  writeFileSync(join(home, 'accounts/judge.json'), account('typesafe', 'judge', upstream.url), { mode: 0o600 })
  const plugins = [
    ...['openai-chat', 'typesafe-systemone', 'chat', 'systemone', 'openai-compat', 'typesafe', 'online'].map((id) => ({ id })),
    { id: 'static-keys', config: { no_project: 'reject', keys: [{ id: 'team', key: callerKey, projects: ['评测'] }] } },
    { id: 'store-keys' },
    { id: 'file', config: { dir: join(home, 'state') } },
    { id: 'ledger', config: { dir: join(home, 'ledger') } },
    { id: 'pricing', config: { dir: join(home, 'pricing'), display_currency: '', catalog_sync: false, models: { 'upstream-model': PRICE } } },
  ]
  const config = { listen: '127.0.0.1:0', data_dir: home, admin: { state_dir: join(home, 'admin') }, plugins }
  writeFileSync(join(home, 'config.yaml'), JSON.stringify(config), { mode: 0o600 })

  const binary = join(home, 'godwit')
  execFileSync(process.env['GO'] || 'go', ['build', '-o', binary, './cmd/godwit'], { cwd: ROOT, stdio: 'inherit' })
  const gateway = spawn(binary, ['serve', '-config', join(home, 'config.yaml')], {
    env: { HOME: home, NO_PROXY: '127.0.0.1' },
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  const exited = once(gateway, 'exit')
  cleanup.push(async () => {
    gateway.kill('SIGTERM')
    assert.deepEqual(await exited, [0, null], log.join('\n'))
  })
  const url = await new Promise<string>((resolve, reject) => {
    createInterface({ input: gateway.stderr }).on('line', (line) => {
      log.push(line)
      const address = line.includes('godwit started') && /\baddr"?[=:]"?([\d.]+:\d+)/.exec(line)?.[1]
      if (address) resolve(`http://${address}`)
    })
    void exited.then(() => reject(new Error(`the gateway stopped:\n${log.join('\n')}`)))
  })
  const bootstrap = JSON.parse(readFileSync(join(home, 'admin/bootstrap-token'), 'utf8')) as { token: string }
  return { url, bootstrapToken: bootstrap.token }
}

const gateway = await startGateway()

async function createCredentials(): Promise<{ adminToken: string; storedKey: string }> {
  const post = async (path: string, body: object, cookie = ''): Promise<Response> => {
    const headers = { 'Content-Type': 'application/json', Origin: gateway.url, Cookie: cookie }
    const response = await fetch(`${gateway.url}/admin/v1${path}`, { method: 'POST', headers, body: JSON.stringify(body) })
    assert.equal(response.status, 200, `${path}: HTTP ${response.status}`)
    return response
  }
  const username = 'root'
  const password = secret()
  await post('/bootstrap', { bootstrap_token: gateway.bootstrapToken, username, password })
  const signedIn = await post('/sign-in', { username, password })
  const cookie = signedIn.headers.getSetCookie().map((value) => value.split(';')[0])
  const create = async (path: string, body: object): Promise<any> => (await post(path, body, cookie.join('; '))).json()
  const { token } = await create('/my/tokens', { name: 'smoke' })
  const { key } = await create('/my/keys', { name: 'smoke', no_project: 'personal' })
  await create('/pricing/overrides/set', { account: 'main', upstream_model: '*', price: PRICE, expected_revision: null })
  await create('/pricing/overrides/set', { account: 'judge', price_rate: '0.50', expected_revision: null })
  return { adminToken: token, storedKey: key }
}

const { adminToken, storedKey } = await createCredentials()
const client = new Godwit({ baseUrl: gateway.url, apiKey: callerKey, adminToken, project: '评测', policy: 'online' })

async function eventually<T>(read: () => Promise<T>, ready: (value: T) => boolean = () => true): Promise<T> {
  const limit = Date.now() + 5000
  let last: unknown
  while (Date.now() < limit) {
    try {
      const value = await read()
      if (ready(value)) return value
      last = value
    } catch (error) {
      if (!(error instanceof AdminError) || error.code !== 'call_not_found') throw error
      last = error
    }
    await delay(25)
  }
  if (last instanceof Error) throw last
  assert.fail(`timed out waiting for ledger entry: ${JSON.stringify(last)}`)
}

test('a real gateway answers chat', async () => {
  const answer = await client.chat('model-a', [{ role: 'user', content: '你好' }], { temperature: 0 }, { deadlineSeconds: 30 })
  assert.equal(answer.text, 'answer')
  assert.equal(answer.input_tokens, 12)
  assert.equal(answer.cache_read_tokens, 3)
  assert.equal(answer.policy, 'online')
  assert.equal(answer.gateway_model, 'model-a')
  assert.equal(answer.upstream_model, 'upstream-model')
  assert.equal(answer.upstream_request_id, 'upstream-1')
  assert.equal(answer.attempts, 1)
  const sent = JSON.parse(upstream.received.at(-1)?.body ?? '')
  assert.equal(sent.model, 'upstream-model')
  assert.equal(sent.temperature, 0)
  assert.deepEqual(sent.messages, [{ role: 'user', content: '你好' }])

  const detail = await eventually(() => client.admin.call(answer.call_id ?? ''))
  assert.equal(detail.project, '评测')
  const { rows } = await eventually(
    () => client.admin.calls({ project: '评测', limit: 5 }),
    ({ rows: listed }) => listed.some(({ id }) => id === answer.call_id),
  )
  assert.deepEqual(rows.map(({ id }) => id), [answer.call_id])
})

test('a real gateway answers System One', async () => {
  const answer = await client.systemone('judge', { message: '今天天气很好' }, {
    positive: { type: 'noul', instructions: 'Is the mood positive?' },
  })
  assert.deepEqual(answer.body.answers, SYSTEM_ONE.answers)
  assert.equal(answer.output_tokens, 20)
  assert.equal(answer.gateway_model, 'judge')
})

test('a real gateway refuses with the errors of the SDK', async () => {
  const wrongKey = new Godwit({ baseUrl: gateway.url, apiKey: secret(), adminToken: secret(), project: '评测' })
  await assert.rejects(wrongKey.chat('model-a', []), AuthenticationError)
  await assert.rejects(client.chat('no-such-model', [{ role: 'user', content: 'x' }]), (error) => {
    assert.ok(error instanceof ModelNotFoundError)
    assert.equal(error.code, 'model_not_found')
    return true
  })
  const noProject = new Godwit({ baseUrl: gateway.url, apiKey: callerKey })
  await assert.rejects(noProject.chat('model-a', [{ role: 'user', content: 'x' }]), (error) => {
    assert.ok(error instanceof RequestRejectedError)
    assert.equal(error.code, 'project_required')
    return true
  })
  await assert.rejects(wrongKey.admin.accounts(), (error) => {
    assert.ok(error instanceof AdminError)
    assert.equal(error.code, 'unauthorized')
    return true
  })
})

test('a real gateway answers every read of the management API', async () => {
  const { admin } = client
  const { accounts } = await admin.accounts()
  assert.deepEqual(accounts.map(({ id }) => id).toSorted(), ['judge', 'main'])
  assert.equal((await admin.account('main')).id, 'main')
  assert.ok((await admin.presets()).presets.length > 0)
  assert.ok((await admin.callsStats({ period: 'last:24h', dimension: 'model' })).total)
  const { events } = await admin.events({ limit: 1 })
  assert.ok(Array.isArray(events))
  await assert.rejects(admin.event('no-such-event'), AdminError)
  assert.ok((await admin.counters()).counters)
  assert.equal(typeof (await admin.status()).version, 'string')
  assert.ok(await admin.config())
  assert.ok((await admin.plugins()).slots)
  assert.equal((await admin.capabilities()).initialized, true)
})

test('a real gateway tells where its prices come from', async () => {
  const { models, overrides, account_rates } = await client.admin.pricing()
  const [model, ...others] = models
  assert.ok(model && others.length === 0)
  assert.deepEqual([model.list_price_source, model.list_price_origin, model.list_price?.input], ['model_default', 'config', 3_000_000])
  const accounts = model.accounts.map(({ account: id, price_source, price_origin, price }) => [id, price_source, price_origin, price?.input])
  assert.deepEqual(accounts, [['judge', 'model_default', 'config', 3_000_000], ['main', 'account_default', 'store', 3]])
  assert.deepEqual(account_rates, [{ account: 'judge', price_rate: '0.5', origin: 'store' }])
  const saved = overrides?.map(({ account: id, upstream_model, price, price_rate, problem }) => [id, upstream_model, price?.currency, price_rate, problem])
  assert.deepEqual(saved, [['judge', null, undefined, '0.5', null], ['main', '*', 'USD', null, null]])
})

test('a real gateway manages the team', async () => {
  const { admin } = client
  const capabilities = await admin.capabilities()
  assert.ok(capabilities.initialized && capabilities.actor && 'team' in capabilities.features)
  const { actor, features } = capabilities
  assert.equal(features.team, true)
  assert.deepEqual((await admin.teamUsers()).users.map(({ id }) => id), [actor.id])
  assert.equal((await admin.teamUser(actor.id)).username, 'root')

  const created = await admin.createProject('lab/eval', { deadline: '90s', max_concurrency: 2 })
  assert.equal(created.origin, 'store')
  const updated = await admin.updateProject('lab/eval', { deadline: null, policy: undefined, queue_limit: 0 })
  assert.deepEqual([updated.deadline, updated.max_concurrency, updated.queue_limit], [null, 2, 0])
  assert.deepEqual(await admin.teamProject('lab/eval'), updated)
  assert.equal((await admin.grantProjectMember(actor.id, 'lab/eval')).result, 'granted')
  assert.equal((await admin.myProject('lab/eval')).name, 'lab/eval')
  assert.ok((await admin.myProjects()).projects.some(({ name }) => name === 'lab/eval'))
  assert.ok((await admin.config()).projects.some(({ name, origin }) => name === 'lab/eval' && origin === 'store'))
  assert.equal((await admin.revokeProjectMember(actor.id, 'lab/eval')).result, 'revoked')
  assert.equal((await admin.deleteProject('lab/eval')).result, 'deleted')
  assert.ok(!(await admin.teamProjects()).projects.some(({ name }) => name === 'lab/eval'))

  await admin.createGroup('night', { members: [actor.id], model_access: { all: true } })
  const group = await admin.updateGroup('night', { new_name: 'day', description: 'Day runs' })
  assert.deepEqual([group.name, group.members.length, group.model_access.all], ['day', 1, true])
  assert.deepEqual(await admin.teamGroup('day'), group)
  const restricted = await admin.changeUserAccess(actor.id, { restrict_models: { models: ['model-a'] } })
  assert.deepEqual(restricted.restrict_models?.models, ['model-a'])
  assert.equal((await admin.changeUserAccess(actor.id, { restrict_models: null })).restrict_models, null)
  assert.equal((await admin.deleteGroup('day')).result, 'deleted')
  assert.deepEqual((await admin.teamGroups()).groups, [])

  assert.ok((await admin.mySources()).sources.length > 0)
  for (const [call, code] of [
    [() => admin.disableUser(actor.id), 'last_admin_protected'],
    [() => admin.teamKey('key_none'), 'not_found'],
    [() => admin.disableKey('key_none'), 'not_found'],
    [() => admin.myKey('key_none'), 'not_found'],
    [() => admin.disableMyKey('key_none'), 'not_found'],
    [() => admin.myCall('99'), 'not_found'],
  ] as const) {
    await assert.rejects(call, (error) => {
      assert.ok(error instanceof AdminError)
      assert.equal(error.code, code)
      return true
    })
  }
})

test('a real gateway shows and disables a stored key and shows its calls', async () => {
  const { admin } = client
  const [key, ...others] = (await admin.teamKeys()).keys
  assert.ok(key && others.length === 0)
  assert.deepEqual([key.name, key.origin, key.owner_username, key.status], ['smoke', 'store', 'root', 'active'])
  assert.deepEqual(await admin.teamKey(key.id), key)
  assert.deepEqual((await admin.teamKeys({ owner: 'usr_none' })).keys, [])
  assert.deepEqual((await admin.myKeys()).keys, [await admin.myKey(key.id)])
  const configured = (await admin.config()).keys.map(({ id, origin, no_project }) => [id, origin, no_project])
  assert.deepEqual(new Set(configured), new Set([[key.id, 'store', 'personal'], ['team', 'config', 'reject']]))

  const owner = new Godwit({ baseUrl: gateway.url, apiKey: storedKey })
  const answer = await owner.chat('model-a', [{ role: 'user', content: 'x' }])
  const { rows } = await eventually(() => admin.myCalls({ key_id: key.id }), (page) => page.rows.length > 0)
  assert.deepEqual(rows.map(({ id, project }) => [id, project]), [[answer.call_id, '~root']])
  assert.equal((await admin.myCall(answer.call_id ?? '')).id, answer.call_id)
  assert.equal((await admin.myCallsStats({ dimension: 'project' })).total.calls, 1)

  assert.equal((await admin.disableMyKey(key.id)).result, 'disabled')
  assert.equal((await admin.disableKey(key.id)).result, 'disabled')
  await assert.rejects(owner.chat('model-a', []), AuthenticationError)
  assert.deepEqual((await admin.myKeys()).keys, [])
  const [archived] = (await admin.myKeys({ include_archived: true })).keys
  assert.equal(archived?.status, 'disabled')
})

test('a real gateway carries out management writes', async () => {
  const { admin } = client
  const definition = {
    adapter: 'openai-compat',
    models: ['model-b'],
    credential: secret(),
    settings: { base_url: `${upstream.url}/v1` },
  }
  const created = await admin.createAccount('extra', definition)
  assert.equal(created.result, 'applied')
  assert.equal(created.reload.ok, true)
  assert.equal((await client.chat('model-b', [{ role: 'user', content: 'x' }])).gateway_model, 'model-b')
  await assert.rejects(admin.createAccount('extra', definition), (error) => {
    assert.ok(error instanceof AdminError)
    assert.equal(error.code, 'account_exists')
    assert.ok(!error.bodyText.includes(definition.credential))
    return true
  })
  assert.equal((await admin.updateAccount('extra', { max_concurrency: 2 })).result, 'applied')
  assert.equal((await admin.clearCooldown('extra')).account, 'extra')
  const { account: id, reset, breaker } = await admin.resetBreaker('extra')
  assert.deepEqual([id, reset, breaker], ['extra', false, (await admin.account('extra')).breaker])
  await assert.rejects(admin.resetBreaker('no-such-account'), (error) => error instanceof AdminError && error.code === 'account_not_found')
  assert.equal((await admin.deleteAccount('extra')).result, 'applied')
  await assert.rejects(admin.account('extra'), AdminError)
  assert.equal((await admin.reload()).ok, true)

  const { tokens } = await admin.myTokens()
  assert.equal(tokens.length, 1)
  assert.equal((await admin.revokeMyToken(tokens[0]?.id ?? '')).revoked, true)
  await assert.rejects(admin.status(), AdminError)
})

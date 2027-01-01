import assert from 'node:assert/strict'
import { type ChildProcessByStdio, execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import type { Readable, Writable } from 'node:stream'
import { after, before, test } from 'node:test'
import { inspect } from 'node:util'

import { type Godwit, GodwitError } from '../dist/index.js'
import { Clock, makeClient, readJsonFiles, ROOT, sharedName } from './support.ts'

interface Scenario {
  id: string
  client: Record<string, unknown>
  call: { operation: string; args: Record<string, any> }
  random?: number[]
  attempt_s?: number[]
  sleep_lag_s?: number
}

const DIRECTORY = join(ROOT, 'api/sdk/scenarios')
const SCENARIOS = readJsonFiles<Scenario>(DIRECTORY)

let stub: ChildProcessByStdio<Writable, Readable, null>
let control: string
let temporary: string

before(async () => {
  temporary = mkdtempSync(join(tmpdir(), 'godwit-js-stub-'))
  const binary = join(temporary, 'sdkstub')
  execFileSync(process.env['GO'] || 'go', ['build', '-o', binary, './tools/sdkstub'], { cwd: ROOT, stdio: 'inherit' })
  stub = spawn(binary, ['-scenarios', DIRECTORY], { stdio: ['pipe', 'pipe', 'inherit'] })
  const [line] = await once(createInterface({ input: stub.stdout }), 'line')
  control = (JSON.parse(line as string) as { control_url: string }).control_url
})

after(async () => {
  if (stub !== undefined) {
    const exited = once(stub, 'exit')
    stub.stdin.end()
    assert.deepEqual(await exited, [0, null])
  }
  rmSync(temporary, { recursive: true, force: true })
})

async function post<T>(path: string, value: unknown): Promise<T> {
  const answer = await fetch(control + path, { method: 'POST', body: JSON.stringify(value) })
  assert.equal(answer.status, 200, answer.ok ? '' : await answer.text())
  return (await answer.json()) as T
}

const start = (id: string): Promise<{ run: string; base_url: string }> => post(`/scenarios/${id}/runs`, {})
const verify = (run: string, seen: object): Promise<{ ok: boolean; failures?: string[] }> =>
  post(`/runs/${run}/verify`, seen)

function controls(args: Record<string, any>): object {
  return { project: args['project'], policy: args['policy'], deadlineSeconds: args['deadline_s'] }
}

function connect(baseUrl: string, scenario: Scenario, clock: Clock): Godwit {
  const { client } = scenario
  return makeClient(
    {
      baseUrl,
      ...controls(client),
      apiKey: client['api_key'] as string,
      adminToken: client['admin_token'] as string,
      maxAttempts: client['max_attempts'] as number,
    },
    clock.runtime(scenario.attempt_s),
  )
}

function invoke(client: Godwit, { operation, args }: Scenario['call']): Promise<unknown> {
  const { admin } = client
  const { account, session, id } = args
  switch (operation) {
    case 'chat':
      return client.chat(args['model'], args['messages'], args['params'], controls(args))
    case 'systemone':
      return client.systemone(args['model'], args['state'], args['questions'], controls(args))
    case 'accounts':
    case 'presets':
    case 'counters':
    case 'status':
    case 'config':
    case 'plugins':
    case 'capabilities':
    case 'reload':
      return admin[operation]()
    case 'my_tokens':
      return admin.myTokens()
    case 'account':
      return admin.account(id)
    case 'call_detail':
      return admin.call(id)
    case 'event_detail':
      return admin.event(id)
    case 'calls':
    case 'events':
      return admin[operation](args['query'])
    case 'calls_stats':
      return admin.callsStats(args['query'])
    case 'revoke_my_token':
      return admin.revokeMyToken(id)
    case 'restore':
      return admin.restore(account)
    case 'clear_cooldown':
      return admin.clearCooldown(account)
    case 'reset_breaker':
      return admin.resetBreaker(account)
    case 'refresh_models':
      return admin.refreshModels(account)
    case 'create_account':
      return admin.createAccount(account, args['definition'], { preset: args['preset'] })
    case 'update_account':
      return admin.updateAccount(account, args['patch'])
    case 'delete_account':
      return admin.deleteAccount(account)
    case 'codex_login_start': {
      const { account: _, ...login } = args
      return admin.codexLoginStart(account, login)
    }
    case 'codex_login_relogin':
      return admin.codexLoginRelogin(account)
    case 'codex_login_status':
      return admin.codexLoginStatus(session)
    case 'codex_login_cancel':
      return admin.codexLoginCancel(session)
    case 'codex_login_wait':
      return admin.codexLoginWait(session, { intervalSeconds: args['interval_s'] })
    default:
      throw new Error(`no call for operation ${operation}`)
  }
}

const IDENTITY = ['call_id', 'policy', 'gateway_model', 'upstream_model', 'account', 'upstream_request_id']
const LOGIN = ['status', 'terminal', 'plan_type', 'error']
const RESULTS: Record<string, string[]> = {
  chat: ['text', 'finish_reason', 'input_tokens', 'output_tokens', 'cache_read_tokens', 'model', ...IDENTITY],
  systemone: ['input_tokens', 'output_tokens', ...IDENTITY],
  restore: ['restored'],
  reload: ['ok'],
  revoke_my_token: ['revoked'],
  codex_login_status: LOGIN,
  codex_login_cancel: LOGIN,
  codex_login_wait: LOGIN,
}

function resultFields(operation: string, result: any): Record<string, unknown> {
  const fields = Object.fromEntries((RESULTS[operation] ?? []).map((name) => [name, result[name] ?? null]))
  if (operation === 'reload') fields['skipped'] = result.skipped.map((source: { source: string }) => source.source)
  return { ...fields, body: operation === 'chat' || operation === 'systemone' ? result.body : result }
}

function errorFields(error: GodwitError): Record<string, unknown> {
  const kinds: string[] = []
  for (let kind = Object.getPrototypeOf(error); kind instanceof Error; kind = Object.getPrototypeOf(kind)) {
    kinds.push(kind.name)
    if (kind === GodwitError.prototype) break
  }
  return {
    kinds,
    status_code: error.statusCode ?? null,
    outcome: error.outcome ?? null,
    code: error.code ?? null,
    call_id: error.callId ?? null,
    body_text: error.bodyText,
    reason: error.reason ?? null,
    retry_after_s: error.retryAfter ?? null,
  }
}

const surfaces = (error: Error): string =>
  [error.stack, String(error), JSON.stringify(error), inspect(error, { showHidden: true, depth: null })].join('\n')

async function observe(scenario: Scenario, clock: Clock, baseUrl: string): Promise<object> {
  const { operation } = scenario.call
  try {
    const result = await invoke(connect(baseUrl, scenario, clock), scenario.call)
    const attempts = (result as { attempts?: number }).attempts ?? null
    return { result: resultFields(operation, result), attempts, text: '' }
  } catch (error) {
    if (error instanceof GodwitError) {
      return { error: errorFields(error), attempts: error.attempts ?? null, text: surfaces(error) }
    }
    if (error instanceof TypeError) return { invalid_argument: true, text: surfaces(error) }
    throw error
  }
}

test('the scenarios are present and unique', () => {
  assert.ok(SCENARIOS.length > 0)
  assert.equal(new Set(SCENARIOS.map(({ id }) => id)).size, SCENARIOS.length)
})

for (const scenario of SCENARIOS) {
  test(sharedName('scenario', scenario.id), async () => {
    const clock = new Clock()
    clock.draws = scenario.random ?? clock.draws
    clock.lag = scenario.sleep_lag_s ?? 0
    const { run, base_url } = await start(scenario.id)
    const seen = (await observe(scenario, clock, base_url)) as { text: string }
    const verdict = await verify(run, {
      ...seen,
      text: [seen.text, ...clock.warnings].join('\n'),
      sleeps_s: clock.sleeps,
    })
    assert.ok(verdict.ok, verdict.failures?.join('\n'))
  })
}

test('the verdict of the stub can fail', async () => {
  const { run } = await start('chat-success')
  const verdict = await verify(run, { invalid_argument: true })
  assert.equal(verdict.ok, false)
  assert.ok(verdict.failures?.length)
})

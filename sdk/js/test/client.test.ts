import assert from 'node:assert/strict'
import { Buffer } from 'node:buffer'
import { after, beforeEach, test } from 'node:test'
import { inspect } from 'node:util'

import * as sdk from '../dist/index.js'
import { headerText, pathEscape, trimSpace, truncate } from '../dist/encoding.js'
import { retryAfterSeconds } from '../dist/answers.js'
import { Redactor } from '../dist/redact.js'
import { ACCOUNTS, CHAT, Clock, makeClient, secret, sendJson, serve } from './support.ts'

const { Godwit } = sdk
const apiKey = secret()
const adminToken = secret()

let answer: { body: unknown; status?: number; headers?: Record<string, string> } = { body: CHAT }
const server = await serve({ after }, (response) => sendJson(response, answer.body, answer.status, answer.headers))
const options = { baseUrl: server.url, apiKey, adminToken }
const client = new Godwit(options)

beforeEach(() => {
  answer = { body: CHAT }
  server.received.splice(0)
})

async function refuses(call: () => unknown): Promise<void> {
  // The argument is wrong, so the error comes from the promise and nothing is sent.
  await assert.rejects(async () => call(), (error) => {
    assert.ok(error instanceof TypeError, String(error))
    assert.ok(!inspect(error).includes(apiKey))
    return true
  })
  assert.equal(server.received.length, 0)
}

const any = (value: unknown): any => value
const LONE = 'a\ud800b'

test('invalid client options are refused without repeating them', () => {
  for (const wrong of [
    { baseUrl: '' },
    { baseUrl: '/v1' },
    { baseUrl: 'ftp://gateway' },
    { baseUrl: 'http://user:pass@gateway' },
    { baseUrl: 'http://gateway?x=1' },
    { baseUrl: 'http://gateway#x' },
    { baseUrl: any(undefined) },
    { apiKey: '' },
    { apiKey: 'two words' },
    { apiKey: 'schlüssel' },
    { apiKey: any(7) },
    { adminToken: 'line\n' },
    { project: '' },
    { project: ' \u0085　' },
    { project: 'a\nb' },
    { project: LONE },
    { policy: '' },
    { deadlineSeconds: 0 },
    { maxAttempts: 0 },
    { maxAttempts: 1.5 },
    { maxAttempts: Infinity },
    { fetch: any('fetch') },
  ]) {
    assert.throws(
      () => new Godwit({ ...options, ...wrong }),
      (error) => {
        assert.ok(error instanceof TypeError, inspect(wrong))
        for (const value of ['two words', 'schlüssel', 'pass@']) assert.ok(!error.message.includes(value))
        return true
      },
      inspect(wrong),
    )
  }
})

test('invalid deadlines are refused before anything is sent', async () => {
  for (const value of [0, -0, -1, 9e-10, 1e-10, Number.MIN_VALUE, 2 ** 63 / 1e9, 1e300, NaN, Infinity, -Infinity, '3', true]) {
    const deadlineSeconds = any(value)
    await refuses(() => client.chat('alias', [], {}, { deadlineSeconds }))
    await refuses(() => client.systemone('alias', {}, {}, { deadlineSeconds }))
  }
  await client.chat('alias', [], {}, { deadlineSeconds: 1e-9 })
  assert.equal(server.received.length, 1)
})

test('empty names and text that is not Unicode are refused', async () => {
  await refuses(() => client.chat('alias', [], {}, { project: '' }))
  await refuses(() => client.chat('alias', [], {}, { project: '\t' }))
  await refuses(() => client.chat('alias', [], {}, { policy: any(3) }))
  await refuses(() => client.chat('alias', [], {}, { project: LONE }))
  await refuses(() => client.chat(LONE, []))
  await refuses(() => client.chat('alias', [{ role: 'user', content: LONE }]))
  await refuses(() => client.chat('alias', [], { [LONE]: 1 }))
  await refuses(() => client.chat('alias', [], { temperature: NaN }))
  await refuses(() => client.systemone('alias', { deep: [{ value: -Infinity }] }, {}))
  await refuses(() => client.admin.account(LONE))
  await refuses(() => client.admin.account(''))
  await refuses(() => client.admin.call(any(undefined)))
  await refuses(() => client.admin.restore(LONE))
  await refuses(() => client.admin.calls({ project: LONE }))
  await refuses(() => client.admin.revokeMyToken(''))
})

test('streaming, fields given twice, unknown filters and missing credentials are refused', async () => {
  await refuses(() => client.chat('alias', [], any({ stream: false })))
  await refuses(() => client.chat('alias', [], any({ model: 'other' })))
  await refuses(() => client.chat('alias', [], any({ messages: [] })))
  await refuses(() => client.admin.calls(any({ invented: 1 })))
  await refuses(() => client.admin.calls(any({ offset: NaN })))
  await refuses(() => client.admin.events(any({ account: ['a'] })))
  for (const intervalSeconds of [0, -1, NaN, Infinity]) {
    await refuses(() => client.admin.codexLoginWait('session', { intervalSeconds }))
  }
  await refuses(() => new Godwit({ baseUrl: server.url, adminToken }).chat('alias', []))
  await refuses(() => new Godwit({ baseUrl: server.url, apiKey }).admin.accounts())
})

test('null and undefined leave an option to the client', async () => {
  const defaults = new Godwit({ ...options, project: 'eval', policy: 'online', deadlineSeconds: 5 })
  await defaults.chat('alias', [], {}, any({ project: null, policy: undefined, deadlineSeconds: null }))
  await defaults.chat('alias', [], {}, { project: ' 评测 组\t', deadlineSeconds: 0.25 })
  const sent = server.received.map(({ headers }) =>
    ['x-godwit-project', 'x-godwit-policy', 'x-godwit-deadline'].map((name) =>
      Buffer.from(String(headers[name]), 'latin1').toString('utf8'),
    ),
  )
  assert.deepEqual(sent, [
    ['eval', 'online', '5'],
    ['评测 组', 'online', '0.25'],
  ])
})

test('a client and its admin part do not show the credentials', () => {
  const shown = [client, client.admin]
    .flatMap((value) => [inspect(value, { showHidden: true, depth: null }), JSON.stringify(value)])
    .join('\n')
  assert.ok(!shown.includes(apiKey) && !shown.includes(adminToken))
})

test('no form of a secret reaches an error', async () => {
  const tricky = 'gwa_a/b"c\\d+e&f'
  const written = [...tricky].map((letter) => `\\u${letter.charCodeAt(0).toString(16).padStart(4, '0')}`).join('')
  const forms = [tricky, JSON.stringify(tricky).slice(1, -1), encodeURIComponent(tricky), written]
  const target = await serve({ after }, (response) => {
    const headers = { 'X-Godwit-Call-Id': `id-${tricky}`, 'X-Godwit-Outcome': encodeURIComponent(tricky) }
    response.writeHead(500, headers).end(`{"error":{"code":"${written}","message":"${forms.join(' ')}"}}`)
  })
  const secretive = new Godwit({ baseUrl: target.url, apiKey: tricky, adminToken: tricky })
  for (const call of [secretive.chat('alias', []), secretive.admin.reload()]) {
    await assert.rejects(call, (error) => {
      assert.ok(error instanceof sdk.GodwitError)
      const shown = `${inspect(error, { showHidden: true })}\n${JSON.stringify(error)}\n${error.bodyText}`
      for (const form of forms) assert.ok(!shown.includes(form), form)
      assert.match(error.bodyText, /\[REDACTED\]/)
      return true
    })
  }
})

test('the credential and proxy of a written account do not reach an error', async () => {
  answer = { status: 400, body: { error: { code: 'invalid_account', message: 'bad sk-up-1 http://u:p@proxy' } } }
  const write = client.admin.createAccount('main', any({ credential: 'sk-up-1', Proxy: 'http://u:p@proxy' }))
  await assert.rejects(write, (error) => {
    assert.ok(error instanceof sdk.AdminError)
    assert.equal(error.code, 'invalid_account')
    assert.equal(JSON.parse(error.bodyText).error.message, 'bad [REDACTED] [REDACTED]')
    return true
  })
})

test('an unfinished literal and invalid escapes are searched as text', () => {
  const redactor = new Redactor(['secret', undefined, ''])
  assert.equal(redactor.body('{"a":"\\x secret"'), '{"a":"\\x [REDACTED]"')
  assert.equal(redactor.body('"\\u0073ecret" "secret'), '"[REDACTED]" "[REDACTED]')
  assert.equal(redactor.body('"plain \\n text"'), '"plain \\n text"')
})

test('unknown fields and enum values reach the caller', async () => {
  const unknown = { ...ACCOUNTS, discovery_storage: 'tape', invented: { deep: [1] } }
  answer = { body: unknown }
  assert.deepEqual(await client.admin.accounts(), unknown)
  answer = { body: { session: 's', status: 'paused', account: 'a' } }
  assert.equal((await client.admin.codexLoginStatus('s')).terminal, true)
  answer = { body: { results: [{ source: 'accounts', result: 'postponed', reason: null }], watch_errors: [], more: 1 } }
  assert.equal((await client.admin.reload()).ok, false)
})

test('missing required fields and wrong types are format errors', async () => {
  const { snapshot_at: _, ...missing } = ACCOUNTS
  for (const body of [missing, { ...ACCOUNTS, accounts: {} }, { ...ACCOUNTS, accounts: [1] }, [], null, 'text']) {
    answer = { body }
    await assert.rejects(client.admin.accounts(), sdk.ResponseFormatError)
  }
  const [choice] = CHAT.choices
  for (const body of [
    [],
    {},
    { ...CHAT, model: 1 },
    { ...CHAT, choices: [] },
    { ...CHAT, choices: [{ ...choice, message: null }] },
    { ...CHAT, choices: [{ message: choice?.message }] },
    { ...CHAT, usage: { prompt_tokens: -1 } },
    { ...CHAT, usage: { prompt_tokens: 1.5 } },
    { ...CHAT, usage: { prompt_tokens: true } },
  ]) {
    answer = { body }
    await assert.rejects(client.chat('alias', []), sdk.ResponseFormatError, inspect(body))
  }
})

test('derived fields do not change what an answer looks like', async () => {
  const body = { results: [], watch_errors: [] }
  answer = { body }
  const reload = await client.admin.reload()
  assert.equal(reload.ok, true)
  assert.deepEqual(reload, body)
  assert.equal(JSON.stringify(reload), JSON.stringify(body))
})

test('a retry is reported as a process warning that names no secret', async (t) => {
  const failing = await serve(t, (response, _, count) => {
    if (count === 1) response.destroy()
    else sendJson(response, CHAT)
  })
  const warned = Promise.withResolvers<Error & { code?: string }>()
  process.once('warning', warned.resolve)
  t.after(() => process.off('warning', warned.resolve))
  await makeClient({ baseUrl: failing.url, apiKey }, { sleep: async () => {} }).chat('alias', [])
  const warning = await warned.promise
  assert.equal(warning.name, 'GodwitRetryWarning')
  assert.equal(warning.code, 'GODWIT_RETRY')
  assert.match(warning.message, /^chat attempt 1 of 3 failed with [A-Z_]+; retrying in \d\.\d{3} s$/)
})

test('maxAttempts 1 sends a call once', async (t) => {
  const failing = await serve(t, (response) => response.destroy())
  const clock = new Clock()
  const single = makeClient({ baseUrl: failing.url, apiKey, maxAttempts: 1 }, clock.runtime())
  await assert.rejects(single.chat('alias', []), (error) => error instanceof sdk.GodwitTransportError && error.attempts === 1)
  assert.equal(failing.received.length, 1)
  assert.deepEqual(clock.sleeps, [])
})

test('Retry-After is read as seconds or as a date', (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: Date.UTC(2026, 0, 1) })
  for (const [value, expected] of [
    ['3', 3],
    ['0', 0],
    ['-0', 0],
    [' 1.5 ', 1.5],
    ['Thu, 01 Jan 2026 00:01:00 GMT', 60],
    ['Wed, 31 Dec 2025 00:00:00 GMT', 0],
    ['-1', undefined],
    ['1e999', undefined],
    ['NaN', undefined],
    ['Infinity', undefined],
    ['0x10', undefined],
    ['soon', undefined],
    ['2026', 2026],
    ['', undefined],
    [undefined, undefined],
  ] as const) {
    assert.equal(retryAfterSeconds(value), expected, value)
  }
})

test('text is encoded the way the gateway reads it', () => {
  assert.equal(pathEscape('a b/ü?#%$&+=:@~'), 'a%20b%2F%C3%BC%3F%23%25$&+=:@~')
  assert.equal(pathEscape('..'), '%2E%2E')
  assert.equal(pathEscape('...'), '...')
  assert.equal(trimSpace('\u0085　\tx y \n'), 'x y')
  assert.equal(trimSpace('﻿x'), '﻿x')
  assert.equal(headerText(Buffer.from('评测').toString('latin1')), '评测')
  assert.equal(headerText('\xfc'), '\xfc')
  const long = '😀'.repeat(3000)
  assert.equal([...truncate(long)].length, 2048)
  assert.equal(truncate('😀'.repeat(2048)), '😀'.repeat(2048))
})

test('the package exports nothing internal', async () => {
  const errors = Object.values(sdk).filter((value) => typeof value === 'function' && value !== Godwit)
  assert.equal(errors.length, 13)
  assert.deepEqual(
    Object.keys(sdk).filter((name) => !name.endsWith('Error')),
    ['ADMIN_REASON_CODES', 'CallDeadlineExceeded', 'Godwit'],
  )
  for (const kind of errors as (typeof sdk.GodwitError)[]) {
    const error = new kind('text')
    assert.ok(error instanceof sdk.GodwitError)
    assert.equal(new Map<string, unknown>(Object.entries(sdk)).get(error.name), kind)
  }
  assert.equal(await import('godwit-sdk'), sdk)
  await assert.rejects(import(any('godwit-sdk/dist/runtime.js')), { code: 'ERR_PACKAGE_PATH_NOT_EXPORTED' })
})

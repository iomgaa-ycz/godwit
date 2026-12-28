import assert from 'node:assert/strict'
import { test } from 'node:test'

import { Godwit } from '../dist/index.js'
import { systemRuntime } from '../dist/runtime.js'
import { CHAT, makeClient, secret, sendJson, serve } from './support.ts'

const apiKey = secret()
const adminToken = secret()
const FETCHES = [undefined, globalThis.fetch]

test('an aborted signal stops a call before anything is sent', async (t) => {
  const server = await serve(t, (response) => sendJson(response, CHAT))
  const reason = new Error('no longer needed')
  const options = { signal: AbortSignal.abort(reason) }
  for (const fetch of FETCHES) {
    const client = new Godwit({ baseUrl: server.url, apiKey, adminToken, fetch })
    await assert.rejects(client.chat('alias', [], {}, options), reason)
    await assert.rejects(client.systemone('alias', {}, {}, options), reason)
    await assert.rejects(client.admin.accounts(options), reason)
    await assert.rejects(client.admin.reload(options), reason)
    await assert.rejects(client.admin.codexLoginWait('session', options), reason)
  }
  assert.equal(server.received.length, 0)
})

for (const phase of ['headers', 'body']) {
  test(`aborting while waiting for the ${phase} closes the connection`, async (t) => {
    for (const fetch of FETCHES) {
      const controller = new AbortController()
      const closed = Promise.withResolvers<void>()
      const server = await serve(t, (response) => {
        response.on('close', closed.resolve)
        if (phase === 'body') response.writeHead(200).write('{')
        setTimeout(() => controller.abort(), 30)
      })
      const client = new Godwit({ baseUrl: server.url, apiKey, fetch })
      await assert.rejects(client.chat('alias', [], {}, { signal: controller.signal }), { name: 'AbortError' })
      await closed.promise
      assert.equal(server.received.length, 1)
    }
  })
}

test('aborting during the wait before a retry ends it at once', async (t) => {
  const server = await serve(t, (response) => response.destroy())
  const controller = new AbortController()
  const client = makeClient(
    { baseUrl: server.url, apiKey },
    {
      warn: () => {},
      sleep: (_, signal) => {
        setTimeout(() => controller.abort(), 20)
        return systemRuntime.sleep(3600, signal)
      },
    },
  )
  await assert.rejects(client.chat('alias', [], {}, { signal: controller.signal }), { name: 'AbortError' })
  assert.equal(server.received.length, 1)
})

test('aborting between two login queries ends the wait', async (t) => {
  const pending = { session: 'session', status: 'pending', account: 'main' }
  const server = await serve(t, (response) => {
    setTimeout(() => controller.abort(), 50)
    sendJson(response, pending)
  })
  const controller = new AbortController()
  const client = new Godwit({ baseUrl: server.url, adminToken })
  const wait = client.admin.codexLoginWait('session', { intervalSeconds: 3600, signal: controller.signal })
  await assert.rejects(wait, { name: 'AbortError' })
  assert.equal(server.received.length, 1)
})

test('a signal keeps no listener after the call', async (t) => {
  const server = await serve(t, (response) => sendJson(response, CHAT))
  const { signal } = new AbortController()
  let listeners = 0
  const count = (name: 'addEventListener' | 'removeEventListener', change: number): void => {
    const original = signal[name].bind(signal) as (...args: unknown[]) => void
    Object.defineProperty(signal, name, {
      value: (...args: unknown[]) => {
        listeners += change
        original(...args)
      },
    })
  }
  count('addEventListener', 1)
  count('removeEventListener', -1)
  await new Godwit({ baseUrl: server.url, apiKey }).chat('alias', [], {}, { signal })
  assert.equal(listeners, 0)
})

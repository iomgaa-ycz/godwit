import assert from 'node:assert/strict'
import { Buffer } from 'node:buffer'
import { execFile } from 'node:child_process'
import { subscribe, unsubscribe } from 'node:diagnostics_channel'
import type http from 'node:http'
import net, { type AddressInfo } from 'node:net'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { promisify } from 'node:util'
import zlib from 'node:zlib'

import { type FetchLike, Godwit, GodwitTransportError, RequestRejectedError, ResponseFormatError } from '../dist/index.js'
import { systemRuntime } from '../dist/runtime.js'
import { ACCOUNTS, CHAT, Clock, makeClient, secret, sendJson, serve, serveRaw } from './support.ts'

const apiKey = secret()
const adminToken = secret()
const TEXT = Buffer.from(JSON.stringify(CHAT))
const chat = (client: Godwit, options = {}) => client.chat('alias', [], {}, options)

async function failure(call: Promise<unknown>): Promise<GodwitTransportError> {
  const error = await call.then(
    () => assert.fail('the call succeeded'),
    (reason: unknown) => reason,
  )
  assert.ok(error instanceof GodwitTransportError, String(error))
  assert.equal(error.statusCode, undefined)
  assert.equal(error.bodyText, '')
  return error
}

const ENCODERS: Record<string, (body: Buffer) => Buffer> = {
  gzip: zlib.gzipSync,
  'x-gzip': zlib.gzipSync,
  GZIP: zlib.gzipSync,
  br: zlib.brotliCompressSync,
  deflate: zlib.deflateSync,
  'deflate, gzip': (body) => zlib.gzipSync(zlib.deflateSync(body)),
  identity: (body) => body,
}

for (const [encoding, encode] of Object.entries(ENCODERS)) {
  test(`an answer with Content-Encoding ${encoding} is decoded`, async (t) => {
    const server = await serve(t, (response) =>
      response.writeHead(200, { 'Content-Encoding': encoding }).end(encode(TEXT)),
    )
    assert.deepEqual((await chat(new Godwit({ baseUrl: server.url, apiKey }))).body, CHAT)
    assert.equal(server.received[0]?.headers['accept-encoding'], 'gzip, deflate, br')
  })
}

test('raw deflate data is decoded', async (t) => {
  const server = await serve(t, (response) =>
    response.writeHead(200, { 'Content-Encoding': 'deflate' }).end(zlib.deflateRawSync(TEXT)),
  )
  assert.equal((await chat(new Godwit({ baseUrl: server.url, apiKey }))).text, 'answer')
})

for (const encoding of ['gzip', 'br', 'deflate']) {
  test(`a complete answer with corrupt ${encoding} data fails and is not resent`, async (t) => {
    const server = await serve(t, (response) =>
      response.writeHead(200, { 'Content-Encoding': encoding }).end('this is not compressed'),
    )
    for (const fetch of [undefined, globalThis.fetch]) {
      server.received.splice(0)
      const clock = new Clock()
      const error = await failure(chat(makeClient({ baseUrl: server.url, apiKey, fetch }, clock.runtime())))
      assert.equal(error.attempts, 1)
      assert.equal(server.received.length, 1)
      assert.deepEqual(clock.sleeps, [])
    }
  })
}

test('a gzip answer that is cut inside the data fails', async (t) => {
  const server = await serve(t, (response) =>
    response.writeHead(200, { 'Content-Encoding': 'gzip' }).end(zlib.gzipSync(TEXT).subarray(0, 20)),
  )
  assert.equal((await failure(chat(new Godwit({ baseUrl: server.url, apiKey })))).attempts, 1)
})

for (const location of ['http://[invalid', '//', '/v1/elsewhere', 'http://127.0.0.1:1/']) {
  test(`a redirect to ${location} is refused`, async (t) => {
    const server = await serve(t, (response) => sendJson(response, {}, 307, { Location: location }))
    for (const fetch of [undefined, globalThis.fetch]) {
      server.received.splice(0)
      await assert.rejects(chat(new Godwit({ baseUrl: server.url, apiKey, fetch })), (error) => {
        assert.ok(error instanceof RequestRejectedError)
        assert.equal(error.statusCode, 307)
        return true
      })
      assert.deepEqual(
        server.received.map(({ target }) => target),
        ['/v1/chat/completions'],
      )
    }
  })
}

test('a management read gives up when the gateway stays silent', async (t) => {
  const server = await serve(t, () => {})
  const clock = new Clock()
  for (const fetch of [undefined, globalThis.fetch]) {
    server.received.splice(0)
    const client = makeClient({ baseUrl: server.url, adminToken, fetch }, { ...clock.runtime(), adminReadSeconds: 0.25 })
    const read = await failure(client.admin.accounts())
    assert.match(read.message, /READ_TIMEOUT/)
    assert.equal(read.attempts, 3)
    assert.equal(server.received.length, 3)
    const write = await failure(client.admin.reload())
    assert.match(write.message, /READ_TIMEOUT/)
    assert.equal(write.attempts, 1)
    assert.equal(server.received.length, 4)
  }
})

test('the read timeout measures silence, not the whole answer', async (t) => {
  const pieces = JSON.stringify(ACCOUNTS).match(/.{1,12}/gs) ?? []
  const server = await serve(t, async (response) => {
    response.writeHead(200)
    for (const piece of pieces) {
      response.write(piece)
      await delay(60)
    }
    response.end()
  })
  const client = makeClient({ baseUrl: server.url, adminToken, maxAttempts: 1 }, { adminReadSeconds: 0.4 })
  assert.ok(pieces.length * 60 > 400)
  assert.deepEqual(await client.admin.accounts(), ACCOUNTS)
})

test('an answer that stalls in the middle of the body times out', async (t) => {
  const server = await serve(t, (response) => void response.writeHead(200).write('{'))
  const client = makeClient({ baseUrl: server.url, adminToken, maxAttempts: 1 }, { adminReadSeconds: 0.05 })
  assert.match((await failure(client.admin.accounts())).message, /READ_TIMEOUT/)
})

test('a request the gateway does not take in times out', async (t) => {
  const server = await serveRaw(t, (socket) => void socket.pause())
  const client = makeClient({ baseUrl: server.url, apiKey, maxAttempts: 1 }, { writeSeconds: 0.1 })
  const large = 'x'.repeat(64 * 1024 * 1024)
  assert.match((await failure(client.chat('alias', [{ role: 'user', content: large }]))).message, /WRITE_TIMEOUT/)
})

test('a connection that is not established times out', async (t) => {
  // The TLS handshake never finishes, because this server does not speak TLS.
  const server = await serveRaw(t, () => {})
  const baseUrl = server.url.replace('http:', 'https:')
  const client = makeClient({ baseUrl, apiKey, maxAttempts: 1 }, { connectSeconds: 0.1 })
  assert.match((await failure(chat(client))).message, /CONNECT_TIMEOUT/)
})

test('a model call waits for the headers without any timer', async (t) => {
  // The built-in fetch gives up after 300 s here, and the resent call would be
  // billed twice. The wait is longer than the 4 s an idle connection is kept.
  const timers = new Map<symbol, number>()
  const after: typeof systemRuntime.after = (seconds, action) => {
    const id = Symbol('timer')
    timers.set(id, seconds)
    const cancel = systemRuntime.after(seconds, action)
    return () => {
      timers.delete(id)
      cancel()
    }
  }
  let sent: http.ClientRequest | undefined
  const started = (message: unknown): void => {
    sent = (message as { request: http.ClientRequest }).request
  }
  subscribe('http.client.request.start', started)
  t.after(() => unsubscribe('http.client.request.start', started))

  const server = await serve(t, async (response) => {
    await delay(4500)
    assert.deepEqual([...timers.values()], [])
    assert.equal(sent?.socket?.timeout, 0)
    sendJson(response, CHAT)
  })
  const answer = await chat(makeClient({ baseUrl: server.url, apiKey }, { after }))
  assert.equal(answer.attempts, 1)
  assert.equal(server.received.length, 1)
})

test('the only limit of a waiting model call is its deadline and 30 seconds', async (t) => {
  const armed: number[] = []
  const server = await serve(t, () => {})
  const after: typeof systemRuntime.after = (seconds, action) => {
    armed.push(seconds)
    return systemRuntime.after(seconds === 37 ? 0.2 : seconds, action)
  }
  const error = await failure(chat(makeClient({ baseUrl: server.url, apiKey, deadlineSeconds: 7 }, { after })))
  assert.match(error.message, /LOCAL_DEADLINE/)
  assert.equal(error.attempts, 1)
  assert.deepEqual(new Set(armed), new Set([37, 10]))
})

test('an incomplete answer is resent', async (t) => {
  const torn = [
    'HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n{}',
    'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n',
    'HTTP/1.1 200 OK\r\nContent-Encoding: gzip\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n\x1f\x8b\r\n',
    'HTTP/1.1 200',
    '',
  ]
  for (const fetch of [undefined, globalThis.fetch]) {
    const server = await serveRaw(t, (socket, count) =>
      socket.end(torn[count - 1] ?? `HTTP/1.1 200 OK\r\nContent-Length: ${TEXT.length}\r\n\r\n${TEXT}`, 'latin1'),
    )
    const clock = new Clock()
    const client = makeClient({ baseUrl: server.url, apiKey, maxAttempts: 9, fetch }, clock.runtime())
    assert.equal((await chat(client)).attempts, torn.length + 1)
    assert.equal(clock.warnings.length, torn.length)
  }
})

test('an answer that ends with the connection is complete', async (t) => {
  const server = await serveRaw(t, (socket) => socket.end(`HTTP/1.1 200 OK\r\n\r\n${TEXT}`))
  assert.equal((await chat(new Godwit({ baseUrl: server.url, apiKey }))).text, 'answer')
})

test('an answer that comes before the whole request was sent counts', async (t) => {
  const server = await serveRaw(t, (socket) =>
    socket.write('HTTP/1.1 413 Too Large\r\nConnection: close\r\nContent-Length: 2\r\n\r\n{}'),
  )
  const large = 'x'.repeat(32 * 1024 * 1024)
  const call = new Godwit({ baseUrl: server.url, apiKey }).chat('alias', [{ role: 'user', content: large }])
  await assert.rejects(call, (error) => error instanceof RequestRejectedError && error.statusCode === 413)
})

test('calls one after another use the same connection', async (t) => {
  const ports = new Set<number | undefined>()
  const server = await serve(t, (response) => {
    ports.add(response.socket?.remotePort)
    sendJson(response, CHAT)
  })
  const client = new Godwit({ baseUrl: server.url, apiKey })
  for (let index = 0; index < 5; index++) await chat(client)
  assert.equal(ports.size, 1)
})

test('proxy variables and Godwit variables in the environment are ignored', async (t) => {
  let proxied = 0
  const proxy = net.createServer((socket) => {
    proxied++
    socket.destroy()
  })
  await new Promise<void>((resolve) => proxy.listen(0, '127.0.0.1', resolve))
  const proxyUrl = `http://127.0.0.1:${(proxy.address() as AddressInfo).port}`
  const server = await serve(t, (response) => sendJson(response, CHAT))
  const script = `
    import { Godwit } from 'godwit-sdk'
    const baseUrl = ${JSON.stringify(server.url)}
    const answer = await new Godwit({ baseUrl, apiKey: 'given' }).chat('alias', [])
    const refusal = await new Godwit({ baseUrl }).chat('alias', []).catch((error) => error.name)
    console.log(answer.text, answer.attempts, refusal)`
  const variables = Object.fromEntries(
    ['HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY', 'http_proxy', 'https_proxy', 'all_proxy'].map((name) => [name, proxyUrl]),
  )
  const { stdout } = await promisify(execFile)(process.execPath, ['--input-type=module', '--eval', script], {
    cwd: import.meta.dirname,
    env: { NODE_USE_ENV_PROXY: '1', ...variables, GODWIT_API_KEY: 'x', GODWIT_ADMIN_TOKEN: 'x', GODWIT_PROJECT: 'x' },
  })
  proxy.close()
  assert.equal(stdout, 'answer 1 TypeError\n')
  assert.equal(proxied, 0)
  assert.equal(server.received.length, 1)
  assert.equal(server.received[0]?.headers.authorization, 'Bearer given')
  assert.equal(server.received[0]?.headers['x-godwit-project'], undefined)
})

test('an injected fetch gets the whole request', async () => {
  const seen: Parameters<FetchLike>[] = []
  const fetch: FetchLike = async (...call) => {
    seen.push(call)
    return new Response(JSON.stringify(CHAT), { headers: { 'X-Godwit-Account': 'main' } })
  }
  const client = new Godwit({ baseUrl: 'https://gateway.test/base/', apiKey, project: '评测', fetch })
  const answer = await chat(client)
  assert.equal(answer.account, 'main')
  assert.equal(seen.length, 1)
  const [[url, init] = assert.fail()] = seen
  assert.equal(url, 'https://gateway.test/base/v1/chat/completions')
  assert.equal(init.method, 'POST')
  assert.equal(init.redirect, 'manual')
  assert.deepEqual(init.headers, {
    'X-Godwit-Project': Buffer.from('评测').toString('latin1'),
    Authorization: `Bearer ${apiKey}`,
    Accept: 'application/json',
    'User-Agent': 'godwit-sdk-js',
    'Content-Type': 'application/json',
  })
  assert.deepEqual(JSON.parse(new TextDecoder().decode(init.body)), { model: 'alias', messages: [] })
})

test('the errors of an injected fetch are resent and reported without their text', async () => {
  const clock = new Clock()
  const fetch: FetchLike = () => Promise.reject(new Error(`failed with ${apiKey}`))
  const error = await failure(chat(makeClient({ baseUrl: 'http://gateway.test', apiKey, fetch }, clock.runtime())))
  assert.equal(error.attempts, 3)
  assert.match(error.message, /FETCH_FAILED/)
  assert.equal(error.cause, undefined)
  assert.ok(![error.stack, ...clock.warnings].join('\n').includes(apiKey))
})

test('an injected fetch that ignores its signal cannot keep a call waiting', async () => {
  const client = new Godwit({ baseUrl: 'http://gateway.test', apiKey, fetch: () => new Promise(() => {}) })
  const controller = new AbortController()
  setTimeout(() => controller.abort(), 20)
  await assert.rejects(chat(client, { signal: controller.signal }), { name: 'AbortError' })
})

test('an id that a URL parser would change is refused with an injected fetch', async () => {
  const client = new Godwit({ baseUrl: 'http://gateway.test', adminToken, fetch: () => assert.fail('a request was sent') })
  await assert.rejects(client.admin.account('..'), TypeError)
})

test('an unreadable body is a format error', async (t) => {
  const server = await serve(t, (response) => response.end(Buffer.from([0x22, 0xff, 0x22])))
  await assert.rejects(chat(new Godwit({ baseUrl: server.url, apiKey })), (error) => {
    assert.ok(error instanceof ResponseFormatError)
    assert.equal(error.bodyText, '"�"')
    return true
  })
})

test('response headers larger than 16 KiB succeed in a single attempt', async (t) => {
  const largeValue = 'a'.repeat(20 * 1024)
  const server = await serveRaw(t, (socket) =>
    socket.end(`HTTP/1.1 200 OK\r\nX-Large-Header: ${largeValue}\r\nContent-Length: ${TEXT.length}\r\n\r\n${TEXT}`),
  )
  const answer = await chat(new Godwit({ baseUrl: server.url, apiKey }))
  assert.equal(answer.text, 'answer')
  assert.equal(answer.attempts, 1)
})

test('an unsolicited 101 switching protocols response fails fast instead of hanging', async (t) => {
  const server = await serveRaw(t, (socket) =>
    socket.end('HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n'),
  )
  const clock = new Clock()
  const error = await failure(chat(makeClient({ baseUrl: server.url, apiKey, maxAttempts: 1 }, clock.runtime())))
  assert.equal(error.attempts, 1)
  assert.match(error.message, /INCOMPLETE_ANSWER/)
})

test('an injected fetch returning a reader-only ReadableStream works', async () => {
  const encoded = new Uint8Array(TEXT)
  let sent = false
  let released = false
  const fetch: FetchLike = async () => ({
    status: 200,
    headers: [['content-type', 'application/json']],
    body: {
      getReader: () => ({
        async read() {
          if (sent) return { done: true }
          sent = true
          return { done: false, value: encoded }
        },
        releaseLock() {
          released = true
        },
      }),
    },
  })
  const answer = await chat(new Godwit({ baseUrl: 'http://gateway.test', apiKey, fetch }))
  assert.equal(answer.text, 'answer')
  assert.equal(released, true)
})

test('an injected fetch returning body undefined does not resend a complete answer', async () => {
  let calls = 0
  const fetch: FetchLike = async () => {
    calls++
    return { status: 200, headers: [['content-type', 'application/json']], body: undefined }
  }
  const client = new Godwit({ baseUrl: 'http://gateway.test', apiKey, maxAttempts: 3, fetch })
  await assert.rejects(chat(client), (error) => {
    assert.ok(error instanceof ResponseFormatError)
    assert.equal(error.attempts, 1)
    return true
  })
  assert.equal(calls, 1)
})

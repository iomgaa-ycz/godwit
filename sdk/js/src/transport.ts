import { Buffer } from 'node:buffer'
import http from 'node:http'
import https from 'node:https'
import { promisify } from 'node:util'
import zlib from 'node:zlib'

import { headerText } from './encoding.js'
import type { Runtime } from './runtime.js'

export interface OutgoingRequest {
  readonly method: string
  /** Escaped path and query, sent exactly as written. */
  readonly target: string
  /** Header values as Latin-1 text, one character per byte. */
  readonly headers: Readonly<Record<string, string>>
  readonly body: Buffer | undefined
  /** Longest silence while waiting for the answer; undefined waits without limit. */
  readonly readSeconds: number | undefined
}

export interface CompleteResponse {
  readonly status: number
  /** Lower-case names; repeated headers are joined with a comma. */
  readonly headers: ReadonlyMap<string, string>
  readonly body: Buffer
}

/** Sends one request. Rejects with a TransportFailure unless the complete answer arrived. */
export type Transport = (request: OutgoingRequest, signal: AbortSignal) => Promise<CompleteResponse>

export class TransportFailure extends Error {
  readonly code: string
  /** Whether the answer was incomplete; a complete answer that cannot be decoded is not resent. */
  readonly incomplete: boolean

  constructor(code: string, incomplete = true) {
    super(code)
    this.code = code
    this.incomplete = incomplete
  }
}

const DECODERS: Record<string, (body: Buffer) => Promise<Buffer>> = {
  gzip: promisify<Buffer, Buffer>(zlib.gunzip),
  'x-gzip': promisify<Buffer, Buffer>(zlib.gunzip),
  br: promisify<Buffer, Buffer>(zlib.brotliDecompress),
  deflate: inflate,
}

const ACCEPT_ENCODING = 'gzip, deflate, br'

// Some servers send raw deflate data under the name "deflate", which means zlib data.
async function inflate(body: Buffer): Promise<Buffer> {
  const zlibFormat = ((body[0] ?? 0) & 0x0f) === 8 && body.readUInt16BE(0) % 31 === 0
  return promisify<Buffer, Buffer>(zlibFormat ? zlib.inflate : zlib.inflateRaw)(body)
}

async function decodeBody(body: Buffer, encodings: string | undefined): Promise<Buffer> {
  if (!encodings || body.length === 0) return body
  let decoded = body
  for (const name of encodings.split(',').toReversed()) {
    const decode = DECODERS[name.trim().toLowerCase()]
    if (decode === undefined) continue
    try {
      decoded = await decode(decoded)
    } catch {
      throw new TransportFailure('CONTENT_DECODING', false)
    }
  }
  return decoded
}

/** A timer that is restarted for every phase and every sign of progress. */
class Watchdog {
  readonly #runtime: Runtime
  readonly #expire: (code: string) => void
  #cancel: () => void = () => {}

  constructor(runtime: Runtime, expire: (code: string) => void) {
    this.#runtime = runtime
    this.#expire = expire
  }

  watch(seconds: number | undefined, code: string): void {
    this.#cancel()
    this.#cancel = seconds === undefined ? () => {} : this.#runtime.after(seconds, () => this.#expire(code))
  }

  stop(): void {
    this.#cancel()
  }
}

const IDLE_CONNECTION_MS = 4000
const WRITE_CHUNK = 64 * 1024
const MAX_HEADER_SIZE = 1024 * 1024

/**
 * The default transport. It uses node:http rather than the built-in fetch,
 * because fetch gives up after 300 seconds without response headers and the
 * resent call would be billed twice. It has no response timeout of its own,
 * never follows a redirect and never uses a proxy.
 */
export function nodeTransport(base: URL, runtime: Runtime): Transport {
  const secure = base.protocol === 'https:'
  const library = secure ? https : http
  const agent = new library.Agent({ keepAlive: true, timeout: IDLE_CONNECTION_MS })
  const hostname = base.hostname.replace(/^\[|\]$/g, '')

  const exchange = (request: OutgoingRequest, signal: AbortSignal): Promise<CompleteResponse> =>
    new Promise((resolve, reject) => {
      const headers: Record<string, string> = { ...request.headers, 'Accept-Encoding': ACCEPT_ENCODING }
      if (request.body !== undefined) headers['Content-Length'] = String(request.body.length)
      const outgoing = library.request({
        agent,
        hostname,
        port: base.port,
        method: request.method,
        path: request.target,
        headers,
        timeout: 0,
        maxHeaderSize: MAX_HEADER_SIZE,
      })

      let settled = false
      const settle = (finish: () => void): void => {
        if (settled) return
        settled = true
        watchdog.stop()
        signal.removeEventListener('abort', abort)
        finish()
      }
      const fail = (code: string): void =>
        settle(() => {
          outgoing.destroy()
          reject(new TransportFailure(code))
        })
      const abort = (): void => fail('ABORTED')
      const watchdog = new Watchdog(runtime, fail)

      let answering = false
      const write = (offset: number): void => {
        const { body } = request
        if (body === undefined || offset >= body.length) {
          outgoing.end()
          return
        }
        outgoing.write(body.subarray(offset, offset + WRITE_CHUNK), (error) => {
          if (error || settled) return
          if (!answering) watchdog.watch(runtime.writeSeconds, 'WRITE_TIMEOUT')
          write(offset + WRITE_CHUNK)
        })
      }

      outgoing.on('error', (error: NodeJS.ErrnoException) => {
        if (!answering) fail(error.code ?? 'CONNECTION_FAILED')
      })
      outgoing.on('close', () => {
        if (!answering) fail('INCOMPLETE_ANSWER')
      })
      outgoing.on('socket', (socket) => {
        const connected = (): void => {
          if (!settled && !answering && !outgoing.writableFinished) {
            watchdog.watch(runtime.writeSeconds, 'WRITE_TIMEOUT')
          }
        }
        if (outgoing.reusedSocket) connected()
        else socket.once(secure ? 'secureConnect' : 'connect', connected)
      })
      outgoing.on('finish', () => {
        if (!settled && !answering) watchdog.watch(request.readSeconds, 'READ_TIMEOUT')
      })
      outgoing.on('response', (incoming) => {
        answering = true
        const chunks: Buffer[] = []
        watchdog.watch(request.readSeconds, 'READ_TIMEOUT')
        incoming.on('data', (chunk: Buffer) => {
          chunks.push(chunk)
          if (!settled) watchdog.watch(request.readSeconds, 'READ_TIMEOUT')
        })
        incoming.on('error', (error: NodeJS.ErrnoException) => fail(error.code ?? 'INCOMPLETE_ANSWER'))
        incoming.on('close', () => fail('INCOMPLETE_ANSWER'))
        incoming.on('end', () => {
          if (!incoming.complete) {
            fail('INCOMPLETE_ANSWER')
            return
          }
          settle(() => {
            if (!outgoing.writableFinished) outgoing.destroy()
            resolve({
              status: incoming.statusCode ?? 0,
              headers: collectHeaders(pairs(incoming.rawHeaders)),
              body: Buffer.concat(chunks),
            })
          })
        })
      })

      signal.addEventListener('abort', abort, { once: true })
      watchdog.watch(runtime.connectSeconds, 'CONNECT_TIMEOUT')
      if (signal.aborted) abort()
      else write(0)
    })

  return async (request, signal) => {
    const response = await exchange(request, signal)
    return { ...response, body: await decodeBody(response.body, response.headers.get('content-encoding')) }
  }
}

function* pairs(raw: readonly string[]): Generator<[string, string]> {
  for (let index = 0; index + 1 < raw.length; index += 2) yield [raw[index] ?? '', raw[index + 1] ?? '']
}

function collectHeaders(entries: Iterable<[string, string]>): Map<string, string> {
  const headers = new Map<string, string>()
  for (const [name, value] of entries) {
    const key = name.toLowerCase()
    const known = headers.get(key)
    const text = headerText(value)
    headers.set(key, known === undefined ? text : `${known}, ${text}`)
  }
  return headers
}

/** The signature of the global fetch, reduced to what the SDK uses. */
export type FetchLike = (
  url: string,
  init: {
    method: string
    headers: Record<string, string>
    body?: Uint8Array<ArrayBuffer>
    redirect: 'manual'
    signal: AbortSignal
  },
) => Promise<FetchResponse>

export interface FetchResponse {
  readonly status: number
  readonly headers: Iterable<[string, string]>
  readonly body?:
    | AsyncIterable<Uint8Array>
    | { getReader(): { read(): Promise<{ done: boolean; value?: Uint8Array | undefined }>; releaseLock?(): void } }
    | null
    | undefined
}

async function* readFetchBody(body: FetchResponse['body']): AsyncGenerator<Uint8Array> {
  if (body === null || body === undefined) return
  if (Symbol.asyncIterator in body) {
    yield* body
    return
  }
  const reader = body.getReader()
  try {
    for (;;) {
      const next = await reader.read()
      if (next.done) return
      if (next.value !== undefined) yield next.value
    }
  } finally {
    reader.releaseLock?.()
  }
}

/** Sends through a fetch the caller supplied. Its own timeouts and proxies stay in force. */
export function fetchTransport(base: URL, runtime: Runtime, send: FetchLike): Transport {
  return async (request, signal) => {
    const url = base.origin + request.target
    // The URL parser resolves "%2E" segments, which would address another route.
    if (new URL(url).href !== url) throw new TypeError('this account, call, event id or name cannot be sent through fetch')
    const local = new AbortController()
    const interrupted = Promise.withResolvers<never>()
    const interrupt = (code: string): void => {
      interrupted.reject(new TransportFailure(code))
      local.abort()
    }
    const abort = (): void => interrupt('ABORTED')
    const watchdog = new Watchdog(runtime, interrupt)

    const exchange = async (): Promise<CompleteResponse> => {
      let received = 0
      let response: FetchResponse | undefined
      let headers = new Map<string, string>()
      try {
        response = await send(url, {
          method: request.method,
          headers: { ...request.headers },
          ...(request.body === undefined ? {} : { body: new Uint8Array(request.body) }),
          redirect: 'manual',
          signal: local.signal,
        })
        headers = collectHeaders(response.headers)
        const chunks: Uint8Array[] = []
        for await (const chunk of readFetchBody(response.body)) {
          chunks.push(chunk)
          received += chunk.length
          if (!local.signal.aborted) watchdog.watch(request.readSeconds, 'READ_TIMEOUT')
        }
        return { status: response.status, headers, body: Buffer.concat(chunks) }
      } catch (error) {
        const code = errorCode(error)
        throw new TransportFailure(code, response === undefined || !isComplete(response.status, headers, received, code))
      }
    }

    signal.addEventListener('abort', abort, { once: true })
    watchdog.watch(request.readSeconds, 'READ_TIMEOUT')
    if (signal.aborted) abort()
    try {
      // A fetch that ignores its signal must not keep the call waiting.
      return await Promise.race([interrupted.promise, exchange()])
    } finally {
      watchdog.stop()
      signal.removeEventListener('abort', abort)
    }
  }
}

function isComplete(status: number, headers: Map<string, string>, received: number, code: string): boolean {
  if (status === 204 || status === 304) return true
  if (headers.has('content-encoding')) return /^(?:Z_|ERR_(?:_ZLIB|BROTLI|ZLIB|_ERROR))/.test(code)
  const length = headers.get('content-length')
  return !headers.has('transfer-encoding') && length !== undefined && /^\d+$/.test(length) && received >= Number(length)
}

function errorCode(error: unknown): string {
  for (let current = error; current instanceof Error; current = current.cause) {
    const { code } = current as NodeJS.ErrnoException
    if (typeof code === 'string' && /^[A-Z][A-Z0-9_]{1,63}$/.test(code)) return code
  }
  return 'FETCH_FAILED'
}

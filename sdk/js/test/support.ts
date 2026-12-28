import { Buffer } from 'node:buffer'
import { randomBytes } from 'node:crypto'
import { readdirSync, readFileSync } from 'node:fs'
import http from 'node:http'
import net, { type AddressInfo } from 'node:net'
import { fileURLToPath } from 'node:url'

import { Godwit, type GodwitOptions } from '../dist/index.js'
import { RUNTIME, type Runtime, systemRuntime } from '../dist/runtime.js'
import type { Transport } from '../dist/transport.js'

export const ROOT = fileURLToPath(new URL('../../..', import.meta.url))

export function readJsonFiles<T>(directory: string): T[] {
  return readdirSync(directory)
    .filter((name) => name.endsWith('.json'))
    .toSorted()
    .map((name) => JSON.parse(readFileSync(`${directory}/${name}`, 'utf8')) as T)
}

/** The parity reporter recognizes shared tests by this name. */
export function sharedName(kind: 'case' | 'scenario', id: string): string {
  return `shared ${kind} ${id}`
}

export const secret = (): string => randomBytes(24).toString('hex')

/** Builds a client with a replaced runtime, which the public options do not offer. */
export function makeClient(options: GodwitOptions, runtime: Partial<Runtime> = {}): Godwit {
  return new Godwit({ ...options, [RUNTIME]: { ...systemRuntime, ...runtime } } as GodwitOptions)
}

/** Time that only moves when the SDK sleeps or a test says so. */
export class Clock {
  now = 0
  draws = [0.25]
  lag = 0
  readonly sleeps: number[] = []
  readonly warnings: string[] = []
  #drawn = 0

  runtime(attemptSeconds: readonly number[] = []): Partial<Runtime> {
    const durations = [...attemptSeconds]
    return {
      now: () => this.now,
      random: () => this.draws[Math.min(this.#drawn++, this.draws.length - 1)] ?? 0,
      sleep: async (seconds) => {
        this.sleeps.push(seconds)
        this.now += seconds + this.lag
      },
      warn: (message) => void this.warnings.push(message),
      wrap:
        (transport): Transport =>
        async (request, signal) => {
          try {
            return await transport(request, signal)
          } finally {
            this.now += durations.shift() ?? 0
          }
        },
    }
  }
}

export interface Received {
  method: string
  target: string
  headers: http.IncomingHttpHeaders
  rawHeaders: string[]
  body: string
}

export type Reply = (response: http.ServerResponse, request: Received, count: number) => unknown

export interface TestServer {
  url: string
  received: Received[]
}

/** A test context, or `{ after }` at the top level of a test file. */
export interface Owner {
  after(hook: () => Promise<void>): void
}

/** Listens on a free port until the test or the file is over. */
async function listen(server: net.Server, owner: Owner, disconnect: () => void): Promise<string> {
  owner.after(async () => {
    disconnect()
    await new Promise<void>((resolve) => server.close(() => resolve()))
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`
}

export async function serve(owner: Owner, reply: Reply): Promise<TestServer> {
  const received: Received[] = []
  const server = http.createServer(async (request, response) => {
    const chunks: Buffer[] = []
    try {
      for await (const chunk of request) chunks.push(chunk as Buffer)
    } catch {
      return
    }
    const { method = '', url: target = '', headers, rawHeaders } = request
    const seen = { method, target, headers, rawHeaders, body: Buffer.concat(chunks).toString('utf8') }
    received.push(seen)
    await reply(response, seen, received.length)
  })
  return { url: await listen(server, owner, () => server.closeAllConnections()), received }
}

/** A server that writes prepared bytes to every connection once a request arrives. */
export async function serveRaw(
  owner: Owner,
  answer: (socket: net.Socket, count: number) => void,
): Promise<TestServer> {
  const sockets = new Set<net.Socket>()
  let count = 0
  const server = net.createServer((socket) => {
    sockets.add(socket)
    socket.on('error', () => {})
    socket.once('data', () => answer(socket, ++count))
  })
  const disconnect = (): void => {
    for (const socket of sockets) socket.destroy()
  }
  return { url: await listen(server, owner, disconnect), received: [] }
}

export function sendJson(
  response: http.ServerResponse,
  value: unknown,
  status = 200,
  headers: http.OutgoingHttpHeaders = {},
): void {
  response.writeHead(status, { 'Content-Type': 'application/json', ...headers }).end(JSON.stringify(value))
}

export const CHAT = {
  model: 'provider-version',
  choices: [{ message: { content: 'answer' }, finish_reason: 'stop' }],
  usage: { prompt_tokens: 12, completion_tokens: 4, prompt_tokens_details: { cached_tokens: 3 } },
}

export const ACCOUNTS = { accounts: [], discovery_storage: 'memory', snapshot_at: '2026-01-01T00:00:00.000000000Z' }

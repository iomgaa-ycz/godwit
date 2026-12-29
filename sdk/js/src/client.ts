import { Admin } from './admin.js'
import type { AdminRequest, Answer, RequestOptions } from './admin-types.js'
import {
  adminError,
  type ChatResponse,
  chatAnswer,
  formatError,
  modelError,
  parseJson,
  type SystemOneResponse,
  systemOneAnswer,
} from './answers.js'
import { type Call, encodeBody, perform } from './call.js'
import { type ControlOptions, type Controls, controlHeaders, resolveControls } from './controls.js'
import { SHAPES } from './generated/shapes.js'
import { Redactor } from './redact.js'
import { type Operation, type Route, ROUTES, routePath, routeQuery } from './routes.js'
import { RUNTIME, type Runtime, systemRuntime } from './runtime.js'
import { isObject, matches } from './shape.js'
import { type CompleteResponse, type FetchLike, fetchTransport, nodeTransport, type Transport } from './transport.js'

export interface GodwitOptions extends ControlOptions {
  /** Root address of the gateway, without /v1. */
  baseUrl: string
  /** Caller key for `chat` and `systemone`. */
  apiKey?: string | undefined
  /** Personal management token (gwa_...) for `admin`. */
  adminToken?: string | undefined
  /** Longest total number of requests per call, including the first one. 1 disables retries. Default 3. */
  maxAttempts?: number | undefined
  /** Replaces the built-in transport, mainly for tests. Its own timeouts, proxies and pools apply. */
  fetch?: FetchLike | undefined
}

/** Per-call options; a control that is left out comes from the client. */
export interface CallOptions extends ControlOptions, RequestOptions {}

export interface ChatMessage {
  role: string
  content?: unknown
  [field: string]: unknown
}

/** Further fields of the request body, such as `temperature`. Streaming is not supported. */
export interface ChatParams {
  model?: never
  messages?: never
  stream?: never
  [field: string]: unknown
}

function parseBaseUrl(value: unknown): URL {
  const url = typeof value === 'string' && URL.canParse(value) ? new URL(value) : undefined
  if (url === undefined || !['http:', 'https:'].includes(url.protocol)) {
    throw new TypeError('baseUrl must be an absolute HTTP(S) URL')
  }
  if (url.username || url.password || url.search || url.hash) {
    throw new TypeError('baseUrl must not contain credentials, a query or a fragment')
  }
  return url
}

function credential(name: string, value: unknown): string | undefined {
  if (value === undefined || value === null) return undefined
  if (typeof value !== 'string' || !/^[\x21-\x7e]+$/.test(value)) {
    throw new TypeError(`${name} must be nonempty printable ASCII without spaces`)
  }
  return value
}

/** Values in a management request that must not come back in an error. */
function requestSecrets(body: object | undefined): string[] {
  const { proxy, definition, patch } = (body ?? {}) as Record<string, unknown>
  const nested = [definition, patch]
    .filter(isObject)
    .flatMap((fields) => Object.entries(fields))
    .filter(([name]) => ['credential', 'proxy'].includes(name.toLowerCase()))
    .map(([, value]) => value)
  return [proxy, ...nested].filter((value) => typeof value === 'string')
}

/**
 * A client for one Godwit gateway. It reads no environment variables, follows
 * no redirects and resends a call only when no complete answer arrived.
 */
export class Godwit {
  /** The management API; needs `adminToken`. */
  readonly admin: Admin
  readonly #prefix: string
  readonly #apiKey: string | undefined
  readonly #adminToken: string | undefined
  readonly #controls: Controls
  readonly #maxAttempts: number
  readonly #runtime: Runtime
  readonly #transport: Transport

  constructor(options: GodwitOptions) {
    const base = parseBaseUrl(options.baseUrl)
    this.#prefix = base.pathname.replace(/\/+$/, '')
    this.#apiKey = credential('apiKey', options.apiKey)
    this.#adminToken = credential('adminToken', options.adminToken)
    this.#controls = resolveControls(options)
    const maxAttempts = options.maxAttempts ?? 3
    if (!Number.isSafeInteger(maxAttempts) || maxAttempts < 1) {
      throw new TypeError('maxAttempts must be a positive integer')
    }
    this.#maxAttempts = maxAttempts
    if (options.fetch !== undefined && typeof options.fetch !== 'function') {
      throw new TypeError('fetch must be a function')
    }
    this.#runtime = (options as { [RUNTIME]?: Runtime })[RUNTIME] ?? systemRuntime
    const transport = options.fetch
      ? fetchTransport(base, this.#runtime, options.fetch)
      : nodeTransport(base, this.#runtime)
    this.#transport = this.#runtime.wrap?.(transport) ?? transport
    this.admin = new Admin(
      (operation, request) => this.#admin(operation, request),
      (seconds, signal) => this.#runtime.sleep(seconds, signal),
    )
  }

  /** Sends a non-streaming chat completion. */
  async chat(
    model: string,
    messages: readonly ChatMessage[],
    params: ChatParams = {},
    options: CallOptions = {},
  ): Promise<ChatResponse> {
    if ('stream' in params) throw new TypeError('stream is not supported')
    if ('model' in params || 'messages' in params) throw new TypeError('params must not contain model or messages')
    return this.#model('chat', '/v1/chat/completions', { model, messages, ...params }, options, chatAnswer)
  }

  /** Asks System One questions about a state. */
  async systemone(
    model: string,
    state: unknown,
    questions: unknown,
    options: CallOptions = {},
  ): Promise<SystemOneResponse> {
    return this.#model('systemone', '/v1/systemone', { model, state, questions }, options, systemOneAnswer)
  }

  async #model<T>(
    operation: string,
    path: string,
    body: object,
    options: CallOptions,
    parse: (response: CompleteResponse, redactor: Redactor, attempts: number) => T,
  ): Promise<T> {
    if (this.#apiKey === undefined) throw new TypeError('apiKey is required for model calls')
    const controls = resolveControls(options, this.#controls)
    const redactor = new Redactor([this.#apiKey, this.#adminToken])
    const { response, attempts } = await this.#perform(
      {
        operation,
        method: 'POST',
        target: path,
        headers: { ...controlHeaders(controls), Authorization: `Bearer ${this.#apiKey}` },
        body: encodeBody(body),
        readSeconds: undefined,
        deadlineSeconds: controls.deadlineSeconds,
        retryable: true,
      },
      options.signal,
    )
    if (!isSuccess(response)) throw modelError(response, redactor, attempts)
    return parse(response, redactor, attempts)
  }

  async #admin<Name extends Operation>(operation: Name, request: AdminRequest): Promise<Answer<Name>> {
    if (this.#adminToken === undefined) throw new TypeError('adminToken is required for management calls')
    const route: Route = ROUTES[operation]
    const target = routePath(route, request.target) + routeQuery(route, { ...request.filters })
    const redactor = new Redactor([this.#apiKey, this.#adminToken, ...requestSecrets(request.body)])
    const { response, attempts } = await this.#perform(
      {
        operation,
        method: route.method,
        target,
        headers: { Authorization: `Bearer ${this.#adminToken}` },
        body: request.body && encodeBody(request.body),
        readSeconds: this.#runtime.adminReadSeconds,
        deadlineSeconds: undefined,
        retryable: route.method === 'GET',
      },
      request.signal,
    )
    if (!isSuccess(response)) throw adminError(response, redactor, attempts)
    const answer = parseJson(response)
    if (!matches(answer, SHAPES[route.answer], SHAPES)) throw formatError(response, redactor, attempts)
    return answer as Answer<Name>
  }

  #perform(call: Omit<Call, 'maxAttempts'>, signal: AbortSignal | undefined): ReturnType<typeof perform> {
    const headers: Record<string, string> = { ...call.headers, Accept: 'application/json', 'User-Agent': 'godwit-sdk-js' }
    if (call.body !== undefined) headers['Content-Type'] = 'application/json'
    return perform(
      { ...call, target: this.#prefix + call.target, headers, maxAttempts: this.#maxAttempts },
      this.#transport,
      this.#runtime,
      signal,
    )
  }
}

function isSuccess(response: CompleteResponse): boolean {
  return response.status >= 200 && response.status < 300
}

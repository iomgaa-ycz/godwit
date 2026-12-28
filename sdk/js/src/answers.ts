import { truncate } from './encoding.js'
import {
  AdminError,
  AuthenticationError,
  CallDeadlineExceeded,
  GatewayInternalError,
  GatewayUnavailableError,
  GodwitError,
  type GodwitErrorFields,
  ModelNotFoundError,
  PermissionDeniedError,
  ProjectFullError,
  RequestRejectedError,
  ResponseFormatError,
  ResultInvalidError,
} from './errors.js'
import type { Redactor } from './redact.js'
import { isObject } from './shape.js'
import type { CompleteResponse } from './transport.js'

type ErrorClass = new (message: string, fields: GodwitErrorFields) => GodwitError

/** Reason codes the gateway itself puts into a model error, and the outcome each one stands for. */
const REASON_OUTCOMES = new Map([
  ['no_sources', 'exhausted'],
  ['retry_exhausted', 'exhausted'],
  ['stalled', 'stalled'],
  ['deadline_exceeded', 'deadline_exceeded'],
  ['result_invalid', 'result_invalid'],
  ['internal_error', 'internal_error'],
])

/** Refusals that only count with this status; an upstream may use the same code for something else. */
const REFUSAL_STATUS = new Map([
  ['project_required', 400],
  ['model_not_allowed', 403],
  ['model_not_found', 404],
  ['project_full', 429],
])

const JSON_TEXT = new TextDecoder('utf-8', { fatal: true })
const ANY_TEXT = new TextDecoder('utf-8', { ignoreBOM: true })

/** Parses the body; undefined when it is not JSON in UTF-8. */
export function parseJson(response: CompleteResponse): unknown {
  try {
    return JSON.parse(JSON_TEXT.decode(response.body))
  } catch {
    return undefined
  }
}

function errorCode(body: unknown): string | undefined {
  if (!isObject(body)) return undefined
  for (const detail of [body['error'], body['detail']]) {
    if (isObject(detail) && typeof detail['code'] === 'string') return detail['code']
  }
  return undefined
}

const DECIMAL = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?$/i
const HTTP_DATE = /^(?:[a-z]{3,9}, )?\d{1,2}[ -][a-z]{3}[ -](?:\d{4}|\d{2}) \d{2}:\d{2}(?::\d{2})? (?:GMT|UTC|[+-]\d{4})$/i

/** Seconds from a Retry-After header; undefined when it is missing or invalid. */
export function retryAfterSeconds(value: string | undefined): number | undefined {
  const trimmed = value?.trim()
  if (!trimmed) return undefined
  if (DECIMAL.test(trimmed)) {
    const seconds = Number(trimmed)
    return Number.isFinite(seconds) && seconds >= 0 ? Math.abs(seconds) : undefined
  }
  const date = HTTP_DATE.test(trimmed) ? Date.parse(trimmed) : Number.NaN
  return Number.isNaN(date) ? undefined : Math.max(0, (date - Date.now()) / 1000)
}

function build(kind: ErrorClass, response: CompleteResponse, redactor: Redactor, fields: GodwitErrorFields): GodwitError {
  const redact = (value: string | undefined): string | undefined =>
    value === undefined ? undefined : redactor.text(value)
  return new kind(`${kind.prototype.name} (HTTP ${response.status})`, {
    ...fields,
    statusCode: response.status,
    outcome: redact(response.headers.get('x-godwit-outcome')),
    callId: redact(response.headers.get('x-godwit-call-id')),
    code: redact(fields.code),
    reason: redact(fields.reason),
    bodyText: truncate(redactor.body(ANY_TEXT.decode(response.body))),
  })
}

export function formatError(response: CompleteResponse, redactor: Redactor, attempts: number): GodwitError {
  return build(ResponseFormatError, response, redactor, { attempts })
}

export function adminError(response: CompleteResponse, redactor: Redactor, attempts: number): GodwitError {
  const body = parseJson(response)
  const detail = isObject(body) ? body['error'] : undefined
  const structured = isObject(detail) && typeof detail['code'] === 'string' && typeof detail['message'] === 'string'
  return build(AdminError, response, redactor, { attempts, code: structured ? String(detail['code']) : undefined })
}

function rejection(status: number): ErrorClass {
  if (status === 401) return AuthenticationError
  if (status === 403) return PermissionDeniedError
  return RequestRejectedError
}

/** Classifies a failed model call: first the refusals of the gateway, then outcome, reason code and status. */
export function modelError(response: CompleteResponse, redactor: Redactor, attempts: number): GodwitError {
  const { status } = response
  const outcome = response.headers.get('x-godwit-outcome')
  const reported = errorCode(parseJson(response))
  const retryAfter = retryAfterSeconds(response.headers.get('retry-after'))

  if (reported !== undefined && REFUSAL_STATUS.get(reported) === status && (outcome ?? 'refused') === 'refused') {
    const fields = { attempts, code: reported }
    if (reported === 'model_not_found') return build(ModelNotFoundError, response, redactor, fields)
    if (reported === 'project_full') return build(ProjectFullError, response, redactor, { ...fields, retryAfter })
    return build(rejection(status), response, redactor, fields)
  }

  const code = reported !== undefined && REASON_OUTCOMES.has(reported) ? reported : undefined
  const kind = modelErrorClass(outcome ?? REASON_OUTCOMES.get(code ?? ''), status)
  const unavailable = kind === GatewayUnavailableError
  return build(kind, response, redactor, {
    attempts,
    code,
    ...(unavailable && { reason: code ?? outcome, retryAfter }),
  })
}

function modelErrorClass(outcome: string | undefined, status: number): ErrorClass {
  switch (outcome) {
    case 'exhausted':
    case 'stalled':
      return GatewayUnavailableError
    case 'deadline_exceeded':
      return CallDeadlineExceeded
    case 'result_invalid':
      return ResultInvalidError
    case 'internal_error':
      return GatewayInternalError
    case 'refused':
    case 'request_rejected':
      return rejection(status)
    case undefined:
      if (status === 503) return GatewayUnavailableError
      return status >= 500 ? GatewayInternalError : rejection(status)
    default:
      // An outcome this SDK does not know must not look like one that is safe to retry.
      return GodwitError
  }
}

/** Who served a call, read from the answer's headers. null when the header is missing. */
export interface CallIdentity {
  readonly call_id: string | null
  readonly policy: string | null
  readonly gateway_model: string | null
  readonly upstream_model: string | null
  readonly account: string | null
  readonly upstream_request_id: string | null
}

export type JsonObject = { readonly [key: string]: unknown }

export interface ChatResponse extends CallIdentity {
  /** Text of the first choice; null when it has none, for example with tool calls. */
  readonly text: string | null
  readonly finish_reason: string | null
  readonly input_tokens: number | null
  readonly output_tokens: number | null
  readonly cache_read_tokens: number | null
  /** The model name in the answer body, as the upstream wrote it. */
  readonly model: string
  /** Requests this SDK sent for the call, including the first one. */
  readonly attempts: number
  /** The complete parsed answer. */
  readonly body: JsonObject
}

export interface SystemOneResponse extends CallIdentity {
  readonly input_tokens: number | null
  readonly output_tokens: number | null
  readonly attempts: number
  /** The complete parsed answer; the answers are in `body.answers`. */
  readonly body: JsonObject & { readonly answers: JsonObject }
}

function identity(headers: ReadonlyMap<string, string>): CallIdentity {
  const vendor = [...headers].find(([name]) => name.endsWith('-request-id') && !name.startsWith('x-godwit-'))
  return {
    call_id: headers.get('x-godwit-call-id') ?? null,
    policy: headers.get('x-godwit-policy') ?? null,
    gateway_model: headers.get('x-godwit-model') ?? null,
    upstream_model: headers.get('x-godwit-upstream-model') ?? null,
    account: headers.get('x-godwit-account') ?? null,
    upstream_request_id: (headers.get('request-id') || headers.get('x-request-id')) ?? vendor?.[1] ?? null,
  }
}

class Malformed extends Error {}

function object(value: unknown): Record<string, unknown> {
  if (!isObject(value)) throw new Malformed()
  return value
}

function optionalObject(value: unknown): Record<string, unknown> {
  return value === undefined ? {} : object(value)
}

function text(value: unknown): string {
  if (typeof value !== 'string') throw new Malformed()
  return value
}

function optionalText(value: unknown): string | null {
  return value === undefined || value === null ? null : text(value)
}

function tokens(value: unknown): number | null {
  if (value === undefined || value === null) return null
  if (!Number.isInteger(value) || (value as number) < 0) throw new Malformed()
  return value as number
}

function parseChat(response: CompleteResponse, attempts: number): ChatResponse {
  const body = object(parseJson(response))
  const usage = optionalObject(body['usage'])
  const { choices } = body
  const choice = object(Array.isArray(choices) ? choices[0] : undefined)
  const finish = choice['finish_reason']
  if (finish === undefined) throw new Malformed()
  return {
    text: optionalText(object(choice['message'])['content']),
    finish_reason: optionalText(finish),
    input_tokens: tokens(usage['prompt_tokens']),
    output_tokens: tokens(usage['completion_tokens']),
    cache_read_tokens: tokens(optionalObject(usage['prompt_tokens_details'])['cached_tokens']),
    model: text(body['model']),
    ...identity(response.headers),
    attempts,
    body,
  }
}

function parseSystemOne(response: CompleteResponse, attempts: number): SystemOneResponse {
  const body = object(parseJson(response))
  const usage = optionalObject(body['usage'])
  object(body['answers'])
  text(body['model'])
  return {
    input_tokens: tokens(usage['input_tokens']),
    output_tokens: tokens(usage['output_tokens']),
    ...identity(response.headers),
    attempts,
    body: body as SystemOneResponse['body'],
  }
}

function parser<T>(parse: (response: CompleteResponse, attempts: number) => T) {
  return (response: CompleteResponse, redactor: Redactor, attempts: number): T => {
    try {
      return parse(response, attempts)
    } catch (error) {
      if (error instanceof Malformed) throw formatError(response, redactor, attempts)
      throw error
    }
  }
}

export const chatAnswer = parser(parseChat)
export const systemOneAnswer = parser(parseSystemOne)

export interface GodwitErrorFields {
  statusCode?: number | undefined
  outcome?: string | undefined
  code?: string | undefined
  callId?: string | undefined
  bodyText?: string | undefined
  reason?: string | undefined
  retryAfter?: number | undefined
  attempts?: number | undefined
}

/**
 * Base class of every error this SDK raises after a request was attempted.
 * Invalid arguments raise a TypeError instead, before anything is sent.
 */
export class GodwitError extends Error {
  /** HTTP status of the answer; undefined when no complete answer arrived. */
  readonly statusCode: number | undefined
  /** X-Godwit-Outcome of the answer. */
  readonly outcome: string | undefined
  /** Reason code. Newer gateways may report codes this SDK does not know. */
  readonly code: string | undefined
  /** X-Godwit-Call-Id of the answer. */
  readonly callId: string | undefined
  /** Answer body with known secrets removed, at most 2048 code points. */
  readonly bodyText: string
  /** Why the gateway was unavailable. */
  readonly reason: string | undefined
  /** Seconds from Retry-After; undefined when the header is missing or invalid, which is not the same as 0. */
  readonly retryAfter: number | undefined
  /** Requests this SDK sent for the call, including the first one. */
  readonly attempts: number | undefined

  constructor(message: string, fields: GodwitErrorFields = {}) {
    super(message)
    this.statusCode = fields.statusCode
    this.outcome = fields.outcome
    this.code = fields.code
    this.callId = fields.callId
    this.bodyText = fields.bodyText ?? ''
    this.reason = fields.reason
    this.retryAfter = fields.retryAfter
    this.attempts = fields.attempts
  }
}

/** The gateway has no usable source right now; `reason` and `retryAfter` say more. */
export class GatewayUnavailableError extends GodwitError {}

/** The gateway gave up at the deadline of the call. */
export class CallDeadlineExceeded extends GodwitError {}

/** The upstream answered, but the gateway judged the result unusable. */
export class ResultInvalidError extends GodwitError {}

export class GatewayInternalError extends GodwitError {}

export class AuthenticationError extends GodwitError {}

export class PermissionDeniedError extends GodwitError {}

/** The gateway or the upstream refused the request itself. */
export class RequestRejectedError extends GodwitError {}

export class ModelNotFoundError extends RequestRejectedError {}

/** The project's queue is full; `retryAfter` may say when to come back. */
export class ProjectFullError extends RequestRejectedError {}

/** A team budget the call counts in has reached its cap; `retryAfter` may say when the budget starts again. */
export class BudgetExceededError extends RequestRejectedError {}

/** A management route answered with an error. */
export class AdminError extends GodwitError {}

/** No complete answer was received or it could not be decoded. The call may still have been billed. */
export class GodwitTransportError extends GodwitError {}

/** A 2xx answer that is not JSON or lacks required fields. */
export class ResponseFormatError extends GodwitError {}

// EXTERNAL: Assign prototype.name explicitly because JS stack traces read it and minifiers rename classes.
for (const [name, kind] of Object.entries({
  GodwitError,
  GatewayUnavailableError,
  CallDeadlineExceeded,
  ResultInvalidError,
  GatewayInternalError,
  AuthenticationError,
  PermissionDeniedError,
  RequestRejectedError,
  ModelNotFoundError,
  ProjectFullError,
  BudgetExceededError,
  AdminError,
  GodwitTransportError,
  ResponseFormatError,
})) {
  Object.defineProperty(kind.prototype, 'name', { value: name, configurable: true, writable: true })
}

/** Every reason code the management contract declares for the routes of this SDK, sorted. */
export const ADMIN_REASON_CODES = Object.freeze([
  'account_changed',
  'account_exists',
  'account_not_found',
  'account_refused',
  'account_write_failed',
  'adapter_unavailable',
  'admin_uninitialized',
  'bad_request',
  'banned',
  'budgets_unavailable',
  'call_not_found',
  'config_read_only',
  'cross_origin',
  'discovery_in_progress',
  'discovery_unavailable',
  'discovery_unsupported',
  'event_not_found',
  'forbidden',
  'generation_changed',
  'insecure_transport',
  'internal_error',
  'invalid_account',
  'last_admin_protected',
  'ledger_failed',
  'ledger_not_ready',
  'ledger_unavailable',
  'login_in_progress',
  'login_session_not_found',
  'login_sessions_full',
  'login_upstream_failed',
  'method_not_allowed',
  'name_conflict',
  'not_found',
  'password_change_required',
  'pricing_unavailable',
  'reload_timeout',
  'reload_unavailable',
  'remote_disabled',
  'restore_in_progress',
  'restore_unavailable',
  'restore_unsupported',
  'template_account',
  'unauthorized',
  'unknown_preset',
] as const)

export type AdminReasonCode = (typeof ADMIN_REASON_CODES)[number]

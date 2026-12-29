// Failures as the blocks word them. A failure is `{ code, status }`; the words
// come from the code alone, never from text the server sent.

import type { ErrorCode } from './contract'

export interface Failure {
  code: string
  status: number
  held?: boolean
  /** The phrase of an invalid account, matched against a fixed table; never shown. */
  message?: string
  /** Whole seconds the gateway asked to wait (its `Retry-After`), when it said. */
  retry_after_s?: number
}

export const BAN_CODES: ReadonlySet<string> = new Set(['banned', 'insecure_transport', 'cross_origin', 'remote_disabled'])

/** Answers that will not change on a retry: the ledger is off or failed, the record or account is not there, the request itself is wrong. */
export const DEFINITIVE_CODES: ReadonlySet<string> = new Set(['ledger_unavailable', 'ledger_failed', 'call_not_found', 'account_not_found', 'event_not_found', 'not_found', 'bad_request'])

export const isLedgerCode = (code: string): boolean => code === 'ledger_unavailable' || code === 'ledger_not_ready' || code === 'ledger_failed'

export const asFailure = (e: unknown): Failure | null => {
  if (typeof e !== 'object' || e === null) return null
  const { code, status } = e as { code?: unknown; status?: unknown }
  if (typeof code !== 'string' || typeof status !== 'number') return null
  const { held, message, retry_after_s } = e as Failure
  return { code, status, ...(held ? { held } : {}), ...(typeof message === 'string' ? { message } : {}), ...(typeof retry_after_s === 'number' ? { retry_after_s } : {}) }
}

export const failureCode = (e: unknown): string => asFailure(e)?.code ?? 'error'
export const isHeld = (e: unknown): boolean => asFailure(e)?.held === true
export const isBan = (e: unknown): boolean => BAN_CODES.has(failureCode(e))
export const isDefinitive = (e: unknown): boolean => DEFINITIVE_CODES.has(failureCode(e))

/** The words key (under `console:block.*`) for a failed read: a ledger state and every definitive answer have words of their own. */
export function blockKey(e: unknown): string {
  const code = failureCode(e)
  if (BAN_CODES.has(code)) return `session.fault.${code}`
  if (isLedgerCode(code) || DEFINITIVE_CODES.has(code)) return `block.${code}`
  return 'block.gateway'
}

export type KnownCode = ErrorCode

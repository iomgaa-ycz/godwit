import type { ErrorCode } from './contract'

export interface Failure {
  code: string
  status: number
  held?: boolean
  message?: string
  retry_after_s?: number
}

export const BAN_CODES: ReadonlySet<string> = new Set(['banned', 'insecure_transport', 'cross_origin', 'remote_disabled'])

export const DEFINITIVE_CODES: ReadonlySet<string> = new Set(['ledger_unavailable', 'ledger_failed', 'pricing_unavailable', 'budgets_unavailable', 'call_not_found', 'account_not_found', 'event_not_found', 'not_found', 'bad_request'])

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

export function blockKey(e: unknown): string {
  const code = failureCode(e)
  if (BAN_CODES.has(code)) return `session.fault.${code}`
  if (isLedgerCode(code) || DEFINITIVE_CODES.has(code)) return `block.${code}`
  return 'block.gateway'
}

export type KnownCode = ErrorCode

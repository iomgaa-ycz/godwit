// The Codex device login as the page follows it: one monotonic state per
// session, the words of each failure, and the check of a limits patch.

import type { CodexLoginStatus, LoginError, LoginState, OpenObject } from '../contract'
import { asFailure, BAN_CODES, failureCode, isHeld } from '../errors'
import { isSuperseded } from '../session'
import { isUnknownResult, planLogin, POOL, type WritePlan } from './writes'

const RANK: Record<LoginState, number> = { pending: 0, writing: 1, done: 2, failed: 2, expired: 2, cancelled: 2 }

export const isTerminal = (s: LoginState): boolean => RANK[s] === 2

export interface Followed {
  state: LoginState
  error: LoginError | null
  /** True once a terminal answer has been taken; later answers change nothing. */
  settled: boolean
}

export const FIRST: Followed = { state: 'pending', error: null, settled: false }

/**
 * Take one `status` or `cancel` answer. A lower rank is dropped; the first
 * terminal answer settles the login and later terminal ones are ignored, so
 * its effects run once. `fresh` is true exactly for that first terminal answer.
 */
export function follow(current: Followed, answer: Pick<CodexLoginStatus, 'status' | 'error'>): { next: Followed; fresh: boolean } {
  const rank: number | undefined = RANK[answer.status]
  // A state the page does not know is no answer it can follow.
  if (rank === undefined || current.settled || rank < RANK[current.state]) return { next: current, fresh: false }
  const terminal = isTerminal(answer.status)
  return { next: { state: answer.status, error: terminal ? (answer.error ?? null) : null, settled: terminal }, fresh: terminal }
}

/** A failed login whose file state is not certain: check before trying again. */
export const needsCheck = (error: LoginError | null): boolean =>
  error === 'write_uncertain' || error === 'account_write_failed' || error === 'account_changed' || error === 'account_refused' || error === 'internal_error'

export type ReloginEnd = 'mismatch' | 'changed' | 'unchanged' | 'unsure'

const UNCHANGED: ReadonlySet<LoginError> = new Set<LoginError>(['account_refused', 'invalid_account', 'adapter_unavailable', 'account_write_failed', 'denied', 'token_exchange_failed', 'upstream_failed'])

export function reloginEnd(error: LoginError | null): ReloginEnd {
  if (error === 'account_mismatch') return 'mismatch'
  if (error === 'account_changed') return 'changed'
  return error !== null && UNCHANGED.has(error) ? 'unchanged' : 'unsure'
}

/** The words key of a failed `start`, from its failure alone; a ban in force is its own code, worded like the banner. */
export function startErrorKey(error: unknown): string {
  const f = asFailure(error)
  if (f && BAN_CODES.has(f.code)) return f.code
  if (!f || f.status === 0 || f.code === 'bad_answer') return 'unsure'
  const known = new Set(['bad_request', 'invalid_account', 'account_exists', 'account_not_found', 'template_account', 'login_in_progress', 'login_sessions_full', 'login_upstream_failed', 'reload_unavailable', 'account_write_failed', 'internal_error', 'adapter_unavailable'])
  return known.has(f.code) ? f.code : 'unsure'
}

/** What a failed `status` or `cancel` means for the dialog. */
export type ReadFailure = 'gone' | 'held' | 'ended' | 'superseded' | 'unknown' | 'refused'

export function readFailure(error: unknown): ReadFailure {
  if (isSuperseded(error)) return 'superseded'
  const f = asFailure(error)
  if (f === null) return 'unknown'
  if (f.code === 'login_session_not_found') return 'gone'
  if (isHeld(f) || BAN_CODES.has(f.code)) return 'held'
  if (failureCode(f) === 'unauthorized') return 'ended'
  return isUnknownResult(f) || f.status >= 500 ? 'unknown' : 'refused'
}

/** The keys of a patch the file does not hold yet, with their wanted values; null when there is no file to compare with, which says nothing about any key. */
export function remainingPatch(patch: OpenObject, file: OpenObject | null): OpenObject | null {
  if (file === null) return null
  const out: OpenObject = {}
  for (const [k, v] of Object.entries(patch)) if (JSON.stringify(file[k] ?? null) !== JSON.stringify(v)) out[k] = v
  return out
}

export function planRelogin(status: string, error: LoginError | null, acct: string): WritePlan {
  if (status === 'done') return planLogin(status, undefined, acct)
  const end = status === 'failed' ? reloginEnd(error) : 'unchanged'
  const stale = end === 'changed' || end === 'unsure'
  return { cls: stale ? 'V' : 'N', refresh: stale ? [['accounts'], ...POOL] : [], remove: [] }
}

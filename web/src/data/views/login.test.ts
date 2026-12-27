import { expect, test } from 'vitest'
import type { LoginError, LoginState } from '../contract'
import { superseded } from '../session'
import { FIRST, follow, isTerminal, needsCheck, readFailure, remainingPatch, startErrorKey, type Followed } from './login'

const STATES: Record<LoginState, boolean> = { pending: false, writing: false, done: true, failed: true, expired: true, cancelled: true }
const answer = (status: LoginState, error?: LoginError) => (error === undefined ? { status } : { status, error })
const run = (...answers: ReturnType<typeof answer>[]): { final: Followed; fresh: boolean[] } => {
  let current = FIRST
  const fresh: boolean[] = []
  for (const a of answers) {
    const step = follow(current, a)
    current = step.next
    fresh.push(step.fresh)
  }
  return { final: current, fresh }
}

test('terminal states are done, failed, expired and cancelled only', () => {
  for (const [state, terminal] of Object.entries(STATES)) expect(isTerminal(state as LoginState), state).toBe(terminal)
})

test('pending, writing, done in order: only the terminal answer is fresh', () => {
  const { final, fresh } = run(answer('pending'), answer('writing'), answer('done'))
  expect(final).toEqual({ state: 'done', error: null, settled: true })
  expect(fresh).toEqual([false, false, true])
})

test('the first terminal answer settles the login; a second done changes nothing and is not fresh', () => {
  const { final, fresh } = run(answer('writing'), answer('done'), answer('done'))
  expect(fresh).toEqual([false, true, false])
  expect(final.settled).toBe(true)
  // A cancel answer and a status answer racing: whichever ends first wins, the other cannot overwrite it.
  expect(run(answer('cancelled'), answer('done'))).toMatchObject({ final: { state: 'cancelled' }, fresh: [true, false] })
  expect(run(answer('failed', 'denied'), answer('done'))).toMatchObject({ final: { state: 'failed', error: 'denied' }, fresh: [true, false] })
})

test('a late pending or writing answer after a terminal one is dropped, and a lower rank never moves the state back', () => {
  expect(run(answer('done'), answer('pending'), answer('writing')).final).toEqual({ state: 'done', error: null, settled: true })
  expect(run(answer('writing'), answer('pending')).final).toEqual({ state: 'writing', error: null, settled: false })
})

test('a cancel answered with the current state writing is writing, not cancelled, and nothing is settled', () => {
  const { final, fresh } = run(answer('pending'), answer('writing'))
  expect(final.state).toBe('writing')
  expect(final.state).not.toBe('cancelled')
  expect(fresh).toEqual([false, false])
})

test('the error rides only on a terminal answer', () => {
  expect(follow(FIRST, answer('writing', 'denied')).next.error).toBeNull()
  expect(follow(FIRST, answer('failed', 'write_uncertain')).next).toEqual({ state: 'failed', error: 'write_uncertain', settled: true })
  expect(follow(FIRST, answer('expired')).next).toEqual({ state: 'expired', error: null, settled: true })
})

test('only the five failures with an uncertain file state ask to check first', () => {
  const table: Record<LoginError, boolean> = {
    denied: false,
    token_exchange_failed: false,
    upstream_failed: false,
    account_exists: false,
    invalid_account: false,
    adapter_unavailable: false,
    write_uncertain: true,
    account_write_failed: true,
    account_changed: true,
    account_refused: true,
    internal_error: true,
    account_mismatch: false,
  }
  expect(Object.keys(table)).toHaveLength(12)
  for (const [error, check] of Object.entries(table)) expect(needsCheck(error as LoginError), error).toBe(check)
  expect(needsCheck(null)).toBe(false)
})

test('a failed start is worded from its code alone; no answer, a bad answer and a code outside the list are unsure', () => {
  for (const code of ['bad_request', 'invalid_account', 'account_exists', 'login_in_progress', 'login_sessions_full', 'login_upstream_failed', 'reload_unavailable', 'account_write_failed', 'internal_error', 'adapter_unavailable'])
    expect(startErrorKey({ code, status: 400, message: 'raw server text' }), code).toBe(code)
  expect(startErrorKey({ code: 'network_error', status: 0 })).toBe('unsure')
  expect(startErrorKey({ code: 'bad_answer', status: 200 })).toBe('unsure')
  expect(startErrorKey({ code: 'brand_new_code', status: 409 })).toBe('unsure')
  expect(startErrorKey(new Error('x'))).toBe('unsure')
  expect(startErrorKey(null)).toBe('unsure')
})

test('a check leaves only the keys the file does not hold yet, with their wanted values', () => {
  const patch = { max_concurrency: 4, first_event_wait: 45, limits: { rpm: 10 } }
  // No file to compare with says nothing about any key: it is not "every key is missing".
  expect(remainingPatch(patch, null)).toBeNull()
  expect(remainingPatch(patch, { adapter: 'codex' })).toEqual(patch)
  expect(remainingPatch(patch, { adapter: 'codex', max_concurrency: 4, first_event_wait: 45, limits: { rpm: 10 } })).toEqual({})
  expect(remainingPatch(patch, { adapter: 'codex', max_concurrency: 4, first_event_wait: 60, limits: { rpm: 11 } })).toEqual({ first_event_wait: 45, limits: { rpm: 10 } })
  expect(remainingPatch({ event_gap_wait: null }, { adapter: 'codex' })).toEqual({})
  expect(remainingPatch({ event_gap_wait: null }, { adapter: 'codex', event_gap_wait: 30 })).toEqual({ event_gap_wait: null })
  expect(remainingPatch({}, { adapter: 'codex' })).toEqual({})
})

test('a status the page does not know is dropped and never moves the state, even before a known one', () => {
  const odd = { status: 'archived' as LoginState }
  expect(follow(FIRST, odd)).toEqual({ next: FIRST, fresh: false })
  const writing = follow(FIRST, answer('writing')).next
  expect(follow(writing, odd)).toEqual({ next: writing, fresh: false })
  expect(run(odd, answer('pending'), answer('done')).final).toMatchObject({ state: 'done', settled: true })
})

test('a failed start under a ban is worded as the ban, not as an answer that did not come', () => {
  for (const code of ['banned', 'insecure_transport', 'cross_origin', 'remote_disabled']) expect(startErrorKey({ code, status: 403 }), code).toBe(code)
})

test('a failed status or cancel is told apart by what it needs next', () => {
  const f = (code: string, status: number, held = false) => ({ code, status, ...(held ? { held } : {}) })
  expect(readFailure(f('login_session_not_found', 404))).toBe('gone')
  expect(readFailure(f('banned', 403))).toBe('held')
  expect(readFailure(f('banned', 403, true))).toBe('held')
  expect(readFailure(f('unauthorized', 401))).toBe('ended')
  expect(readFailure(superseded())).toBe('superseded')
  for (const e of [f('network_error', 0), f('bad_answer', 200), f('internal_error', 500), f('http_503', 503), new Error('chunk'), null]) expect(readFailure(e), JSON.stringify(e)).toBe('unknown')
  expect(readFailure(f('bad_request', 400))).toBe('refused')
})

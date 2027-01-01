import { expect, test } from 'vitest'
import { accountKey, isUnknownResult, planLogin, planStart, planWrite, type WriteClass, type WriteKind } from './writes'

const ACCOUNTS = ['accounts']
const STATUS = ['status']
const EVENTS = ['events']
const BUDGETS = [['budgets'], ['my_budgets']]
const PRICES = [['pricing'], ...BUDGETS]
const ACCT = accountKey('a.b')
const ALL = [ACCOUNTS, ACCT, STATUS, EVENTS]
const fail = (code: string, status: number) => ({ code, status })
const NET = fail('network_error', 0)

type Row = [string, WriteKind, unknown, WriteClass, readonly unknown[], readonly unknown[]]

const ROWS: Row[] = [
  ['price set', 'pricing', null, 'A', PRICES, []],
  ['price revision_conflict', 'pricing', fail('revision_conflict', 409), 'N', PRICES, []],
  ['price not_found', 'pricing', fail('not_found', 404), 'N', PRICES, []],
  ['price internal_error', 'pricing', fail('internal_error', 500), 'U', PRICES, []],
  ['price without an answer', 'pricing', NET, 'U', PRICES, []],
  ['price price_not_convertible', 'pricing', fail('price_not_convertible', 400), 'N', [], []],
  ['price pricing_unavailable', 'pricing', fail('pricing_unavailable', 503), 'N', [], []],
  ['breaker reset', 'reset_breaker', null, 'A', ALL, []],
  ['create applied', 'create', null, 'A', ALL, []],
  ['update applied', 'update', null, 'A', ALL, []],
  ['create bad_request', 'create', fail('bad_request', 400), 'N', [], []],
  ['create invalid_account', 'create', fail('invalid_account', 400), 'N', [], []],
  ['create unknown_preset', 'create', fail('unknown_preset', 400), 'N', [], []],
  ['create adapter_unavailable', 'create', fail('adapter_unavailable', 400), 'N', [], []],
  ['create account_exists', 'create', fail('account_exists', 409), 'N', [ACCOUNTS], []],
  ['create account_changed', 'create', fail('account_changed', 409), 'N', [ACCOUNTS, ACCT], []],
  ['update account_changed', 'update', fail('account_changed', 409), 'N', [ACCOUNTS, ACCT], []],
  ['update account_not_found', 'update', fail('account_not_found', 404), 'N', [ACCOUNTS], [ACCT]],
  ['create account_refused', 'create', fail('account_refused', 409), 'V', ALL, []],
  ['update account_write_failed', 'update', fail('account_write_failed', 500), 'V', ALL, []],
  ['update internal_error', 'update', fail('internal_error', 500), 'V', ALL, []],
  ['create reload_unavailable', 'create', fail('reload_unavailable', 503), 'U', ALL, []],
  ['update reload_timeout', 'update', fail('reload_timeout', 504), 'U', ALL, []],
  ['update network', 'update', NET, 'U', ALL, []],
  ['create bad_answer', 'create', fail('bad_answer', 200), 'U', ALL, []],
  ['update a failure that is not one', 'update', new Error('boom'), 'U', ALL, []],
  ['create method_not_allowed', 'create', fail('method_not_allowed', 405), 'N', [], []],
  ['delete applied', 'delete', null, 'A', [ACCOUNTS, STATUS, EVENTS], [ACCT]],
  ['delete account_not_found', 'delete', fail('account_not_found', 404), 'N', [ACCOUNTS, STATUS, EVENTS], [ACCT]],
  ['delete account_changed', 'delete', fail('account_changed', 409), 'N', ALL, []],
  ['delete account_refused', 'delete', fail('account_refused', 409), 'V', ALL, []],
  ['delete 500', 'delete', fail('account_write_failed', 500), 'V', ALL, []],
  ['delete 503', 'delete', fail('reload_unavailable', 503), 'U', ALL, []],
  ['delete 504', 'delete', fail('reload_timeout', 504), 'U', ALL, []],
  ['delete network', 'delete', NET, 'U', ALL, []],
  ['delete bad_request', 'delete', fail('bad_request', 400), 'N', [], []],
  ['clear applied', 'clear', null, 'A', ALL, []],
  ['restore applied', 'restore', null, 'A', ALL, []],
  ['refresh applied', 'refresh', null, 'A', ALL, []],
  ['refresh account_not_found', 'refresh', fail('account_not_found', 404), 'N', [ACCOUNTS], [ACCT]],
  ['refresh template_account', 'refresh', fail('template_account', 400), 'N', [], []],
  ['refresh discovery_unsupported', 'refresh', fail('discovery_unsupported', 400), 'N', [], []],
  ['refresh discovery_unavailable', 'refresh', fail('discovery_unavailable', 503), 'N', [], []],
  ['restore restore_unsupported', 'restore', fail('restore_unsupported', 400), 'N', [], []],
  ['restore restore_unavailable', 'restore', fail('restore_unavailable', 503), 'N', [], []],
  ['clear generation_changed', 'clear', fail('generation_changed', 409), 'N', ALL, []],
  ['refresh discovery_in_progress', 'refresh', fail('discovery_in_progress', 409), 'N', [ACCOUNTS, ACCT], []],
  ['restore restore_in_progress', 'restore', fail('restore_in_progress', 409), 'N', [ACCOUNTS, ACCT], []],
  ['clear 500', 'clear', fail('internal_error', 500), 'U', ALL, []],
  ['restore network', 'restore', NET, 'U', ALL, []],
  ['clear bad_request', 'clear', fail('bad_request', 400), 'N', [], []],
  ['budget saved', 'budget', null, 'A', BUDGETS, []],
  ['budget too_many_budgets', 'budget', fail('too_many_budgets', 409), 'N', BUDGETS, []],
  ['budget pricing_unavailable', 'budget', fail('pricing_unavailable', 503), 'N', [], []],
  ['budget 500', 'budget', fail('internal_error', 500), 'U', BUDGETS, []],
]

test.each(ROWS)('%s', (_name, kind, error, cls, refresh, remove) => {
  expect(planWrite(kind, 'a.b', error)).toEqual({ cls, refresh, remove })
})

test('a refresh_models answer that said failed is still an applied write and marks the account detail stale', () => {
  const plan = planWrite('refresh', 'x', null)
  expect(plan.cls).toBe('A')
  expect(plan.refresh).toContainEqual(['account', { id: 'x' }])
  expect(plan.refresh).toContainEqual(ACCOUNTS)
})

test('a reload marks every config-derived key stale, the account details and the events included, whatever the outcome that is not a refusal', () => {
  const keys = (plan: { refresh: readonly unknown[] }) => plan.refresh.map((k) => JSON.stringify(k)).sort()
  const expected = [['capabilities'], ['config'], ['plugins'], ['presets'], ['pricing'], ['status'], ['events'], ['accounts'], ['account'], ['team_projects'], ['team_project'], ['my_projects'], ['my_project'], ['my_sources'], ['budgets'], ['my_budgets']].map((k) => JSON.stringify(k)).sort()
  expect(planWrite('reload', '', null)).toMatchObject({ cls: 'A', remove: [] })
  expect(keys(planWrite('reload', '', null))).toEqual(expected)
  for (const f of [fail('reload_unavailable', 503), fail('reload_timeout', 504), NET, fail('bad_answer', 200)]) {
    expect(planWrite('reload', '', f).cls, f.code).toBe('U')
    expect(keys(planWrite('reload', '', f)), f.code).toEqual(expected)
  }
  expect(planWrite('reload', '', fail('method_not_allowed', 405))).toEqual({ cls: 'N', refresh: [], remove: [] })
})

test('an account key is per id and encodes no identifier twice', () => {
  expect(accountKey('a.b')).toEqual(['account', { id: 'a.b' }])
  expect(accountKey('a')).not.toEqual(accountKey('b'))
})

test('a result is unknown when no complete answer came or the reload outcome is not known', () => {
  expect(isUnknownResult(null)).toBe(false)
  for (const f of [NET, fail('bad_answer', 200), fail('reload_unavailable', 503), fail('reload_timeout', 504), fail('http_502', 502)]) expect(isUnknownResult(f), f.code).toBe(true)
  for (const f of [fail('account_refused', 409), fail('internal_error', 500), fail('bad_request', 400), fail('http_404', 404)]) expect(isUnknownResult(f), f.code).toBe(false)
})

test('a finished Codex login marks the pool stale only when the file may have changed', () => {
  expect(planLogin('done', undefined, 'c')).toEqual({ cls: 'A', refresh: [ACCOUNTS, accountKey('c'), STATUS, EVENTS], remove: [] })
  expect(planLogin('failed', 'account_exists', 'c')).toEqual({ cls: 'N', refresh: [ACCOUNTS], remove: [] })
  for (const e of ['write_uncertain', 'account_write_failed', 'account_changed', 'account_refused', 'internal_error'])
    expect(planLogin('failed', e, 'c'), e).toEqual({ cls: 'V', refresh: [ACCOUNTS, accountKey('c'), STATUS, EVENTS], remove: [] })
  for (const e of ['denied', 'token_exchange_failed', 'upstream_failed', 'invalid_account', 'adapter_unavailable', undefined]) expect(planLogin('failed', e, 'c'), String(e)).toEqual({ cls: 'N', refresh: [], remove: [] })
  for (const s of ['pending', 'writing', 'expired', 'cancelled']) expect(planLogin(s, undefined, 'c'), s).toEqual({ cls: 'N', refresh: [], remove: [] })
})

test('a failed Codex start marks the account list stale only when the name was taken', () => {
  expect(planStart({ code: 'account_exists', status: 409 })).toEqual({ cls: 'N', refresh: [ACCOUNTS], remove: [] })
  for (const f of [fail('login_in_progress', 409), fail('invalid_account', 400), NET, fail('banned', 403)]) expect(planStart(f), f.code).toEqual({ cls: 'N', refresh: [], remove: [] })
})

import { expect, test } from 'vitest'
import { planRelogin, reloginEnd, startErrorKey } from './login'
import { manualEntry, primaryOf, secondaryRelogin } from './accounts'
import { planStart } from './writes'
import type { LoginError } from '../contract'

const needy = { needs_person: true, credential_locked: true }

test('a locked Codex account has the sign-in-again entry, any other locked account the edit entry', () => {
  expect(manualEntry({ ...needy, adapter: 'codex' }, null)).toEqual({ kind: 'relogin' })
  for (const adapter of ['openai-compat', 'anthropic']) expect(manualEntry({ ...needy, adapter }, null)).toEqual({ kind: 'edit' })
  expect(manualEntry({ needs_person: false, credential_locked: true, adapter: 'codex' }, null)).toBeNull()
})

test('the quiet entry belongs to a Codex account whose main button is not already the sign-in again', () => {
  const locked = primaryOf({ ...needy, adapter: 'codex', state: 'locked', can_restore_quota: false }, null)
  const calm = primaryOf({ needs_person: false, credential_locked: false, adapter: 'codex', state: 'normal', can_restore_quota: false }, null)
  expect(secondaryRelogin({ adapter: 'codex' }, locked)).toBeNull()
  expect(secondaryRelogin({ adapter: 'codex' }, calm)).toEqual({ kind: 'relogin' })
  expect(secondaryRelogin({ adapter: 'codex' }, { manual: { kind: 'config' } })).toEqual({ kind: 'relogin' })
  expect(secondaryRelogin({ adapter: 'openai-compat' }, calm)).toBeNull()
})

test.each([
  ['account_mismatch', 'mismatch'],
  ['account_changed', 'changed'],
  ['account_refused', 'unchanged'],
  ['invalid_account', 'unchanged'],
  ['adapter_unavailable', 'unchanged'],
  ['account_write_failed', 'unchanged'],
  ['denied', 'unchanged'],
  ['token_exchange_failed', 'unchanged'],
  ['upstream_failed', 'unchanged'],
  ['write_uncertain', 'unsure'],
  ['internal_error', 'unsure'],
  ['account_exists', 'unsure'],
  [null, 'unsure'],
  ['made_up', 'unsure'],
])('how a failed sign-in again ended: %s is %s', (error, end) => {
  expect(reloginEnd(error as LoginError | null)).toBe(end)
})

test('a start refused for a missing or a template account has its own words key, and a missing one marks the list stale', () => {
  expect(startErrorKey({ code: 'account_not_found', status: 404 })).toBe('account_not_found')
  expect(startErrorKey({ code: 'template_account', status: 400 })).toBe('template_account')
  expect(planStart({ code: 'account_not_found', status: 404 }).refresh).toEqual([['accounts']])
  expect(planStart({ code: 'template_account', status: 400 }).refresh).toEqual([])
})

test('a relogin marks only the lists stale for a changed or uncertain file, the account too for a done login, and nothing for the rest', () => {
  const stale = [['accounts'], ['status'], ['events']]
  expect(planRelogin('done', null, 'a').refresh).toEqual([['accounts'], ['account', { id: 'a' }], ['status'], ['events']])
  for (const e of ['account_changed', 'write_uncertain', 'internal_error', null] as const) expect(planRelogin('failed', e, 'a').refresh).toEqual(stale)
  for (const e of ['account_mismatch', 'account_refused', 'account_write_failed', 'denied'] as const) expect(planRelogin('failed', e, 'a').refresh).toEqual([])
  for (const s of ['expired', 'cancelled', 'pending']) expect(planRelogin(s, null, 'a').refresh).toEqual([])
})

test('an operator action as the main button still has the quiet sign-in-again entry', () => {
  expect(secondaryRelogin({ adapter: 'codex' }, { ops: 'clear_cooldown' })).toEqual({ kind: 'relogin' })
})

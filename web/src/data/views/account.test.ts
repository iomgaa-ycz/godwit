import { expect, test } from 'vitest'
import { createWorld } from '../../mock/contract/world'
import type { AccountDetailView, Discovery, StatsGroup } from '../contract'
import { attemptsOf, coverOf, discoveryView, emptyWindow, failureOn, FIRST_PROJECTS, fileEditable, rankProjects, settingsView, shownFile, watchdogOf } from './account'

const json = <T>(v: unknown): T => JSON.parse(JSON.stringify(v))
const disc = (over: Partial<Discovery>): Discovery => ({ models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null, ...over })
const file = (rest: Record<string, unknown>): NonNullable<AccountDetailView['file']> => ({ adapter: 'openai-compat', ...rest })

test('discovery tells four situations apart: unsupported, never fetched, a good list, only a failure', () => {
  expect(discoveryView(null)).toEqual({ kind: 'unsupported' })
  expect(discoveryView(disc({}))).toEqual({ kind: 'never' })
  expect(discoveryView(disc({ attempted_at: '2026-12-17T08:00:00Z' }))).toEqual({ kind: 'never' })
  expect(discoveryView(disc({ models: [], fetched_at: '2026-12-17T08:00:00Z' }))).toMatchObject({ kind: 'listed', models: [] })
  expect(discoveryView(disc({ last_error: 'http_status', last_error_status: 503 }))).toEqual({ kind: 'failed', lastError: 'http_status', lastStatus: 503 })
})

test('a good list and a later failure sit together; the list is not discarded for the failure', () => {
  const both = discoveryView(disc({ models: ['m1', 'm2'], fetched_at: '2026-12-17T07:00:00Z', last_error: 'timeout', last_error_status: null }))
  expect(both).toEqual({ kind: 'listed', models: ['m1', 'm2'], fetchedAt: '2026-12-17T07:00:00Z', lastError: 'timeout', lastStatus: null })
})

test('a settings key that is absent or null is "not configured", {} is empty, an object lists keys, anything else is a defect', () => {
  expect(settingsView(null)).toEqual({ kind: 'none' })
  expect(settingsView(file({}))).toEqual({ kind: 'none' })
  expect(settingsView(file({ settings: null }))).toEqual({ kind: 'none' })
  expect(settingsView(file({ settings: {} }))).toEqual({ kind: 'empty' })
  expect(settingsView(file({ settings: { plan: 'lite' } }))).toEqual({ kind: 'keys', settings: { plan: 'lite' } })
  for (const raw of ['"text"', '[]', '[1]', '3', 'true']) expect(settingsView(file({ settings: JSON.parse(raw) })), raw).toEqual({ kind: 'bad' })
})

test('the file as shown never has the credential or the proxy, and the file itself is not touched', () => {
  const f = file({ credential: 'sk-secret', proxy: 'http://user:pw@proxy:3128', settings: { plan: 'lite' }, first_event_wait: 45, models: ['a'] })
  const shown = shownFile(f)
  expect(Object.keys(shown).sort()).toEqual(['adapter', 'first_event_wait', 'models', 'settings'])
  expect(JSON.stringify(shown)).not.toMatch(/sk-secret|proxy|pw@/)
  expect(f).toHaveProperty('credential', 'sk-secret')
})

test('the file may be read and edited only while its status is current or changed', () => {
  const status: Record<AccountDetailView['file_status'], boolean> = { current: true, changed: true, missing: false, invalid: false, unreadable: false }
  for (const [s, editable] of Object.entries(status)) expect(fileEditable(json<AccountDetailView['file_status']>(s)), s).toBe(editable)
})

test('the watchdog keys read numbers only; a missing file or key is unset, never zero', () => {
  expect(watchdogOf(null)).toEqual([{ key: 'first_event_wait', seconds: null }, { key: 'event_gap_wait', seconds: null }])
  expect(watchdogOf(file({ first_event_wait: 45, event_gap_wait: '30' }))).toEqual([{ key: 'first_event_wait', seconds: 45 }, { key: 'event_gap_wait', seconds: null }])
  expect(watchdogOf(file({ event_gap_wait: 0 }))[1]).toEqual({ key: 'event_gap_wait', seconds: 0 })
})

test('a window is empty when its start is not before its end, compared as nine-digit text', () => {
  const w = (from: string, to: string) => ({ from, to })
  expect(emptyWindow(w('2026-12-17T01:00:00.000000000Z', '2026-12-17T02:00:00.000000000Z'))).toBe(false)
  expect(emptyWindow(w('2026-12-17T02:00:00.000000000Z', '2026-12-17T02:00:00.000000000Z'))).toBe(true)
  expect(emptyWindow(w('2026-12-17T03:00:00.000000000Z', '2026-12-17T02:00:00.000000000Z'))).toBe(true)
  expect(emptyWindow(w('2026-12-17T02:00:00.000000001Z', '2026-12-17T02:00:00.000000002Z'))).toBe(false)
  expect(FIRST_PROJECTS).toBe(10)
})

test('the attempts of an account come from its own group of dimension=account, not from the call counts', async () => {
  const world = createWorld()
  const sample = (await world.callsStats({ dimension: 'account' })).groups?.[0] as StatsGroup
  const group = (key: string, calls: number, attempts: number, failed: number): StatsGroup => ({ ...sample, key, calls, attempts, failed_attempts: failed })
  // One call: A succeeded on its second attempt after failing on B; A has two attempts, none failed.
  const groups = [group('A', 1, 2, 0), group('B', 1, 1, 1)]
  expect(attemptsOf(groups, 'A')).toEqual({ attempts: 2, failed: 0 })
  expect(attemptsOf(groups, 'B')).toEqual({ attempts: 1, failed: 1 })
  expect(attemptsOf(groups, 'C')).toBeUndefined()
  expect(attemptsOf(undefined, 'A')).toBeUndefined()
  expect(attemptsOf([], 'A')).toBeUndefined()
})

test('a failure on an account is its own attempt in the path when the call ended elsewhere', () => {
  const path = [{ kind: 'attempt', account: 'a', status: 401, category: 'source_dead' as const }, { kind: 'attempt', account: 'b', status: 200, category: null }]
  const last = { account: 'a', status: 502, category: 'transient' as const, marks: [] }
  expect(failureOn({ last_failure: null, attempt_path: path }, 'a')).toEqual({ status: 401, word: 'source_dead' })
  expect(failureOn({ last_failure: last, attempt_path: path }, 'a')).toEqual({ status: 502, word: 'transient' })
  expect(failureOn({ last_failure: { ...last, account: 'c' }, attempt_path: path }, 'b')).toEqual({ status: 502, word: 'transient' })
  expect(failureOn({ last_failure: null, attempt_path: null }, 'a')).toBeNull()
})

test('a failure on an account has the word the page of the call gives it: a 429 is a rate limit, an upstream nobody reached is unreached', () => {
  const last = { account: 'a', status: 429, category: 'transient' as const, marks: ['pushback' as const] }
  expect(failureOn({ last_failure: last, attempt_path: null }, 'a')).toEqual({ status: 429, word: 'pushback_429' })
  expect(failureOn({ last_failure: null, attempt_path: [{ kind: 'attempt', ...last, status: null, marks: ['unreached'] }] }, 'a')).toEqual({ status: null, word: 'unreached' })
})

test('the listed projects are the busiest ten, ties by name, the null group never among them', () => {
  const g = (key: string | null, calls: number) => ({ key, calls }) as StatsGroup
  const ranked = rankProjects([g(null, 99), ...Array.from({ length: 10 }, (_, i) => g(`a${String(i).padStart(2, '0')}`, 1)), g('z', 1000), g('m', 1)])
  expect(ranked.slice(0, FIRST_PROJECTS).map((x) => x.key)).toEqual(['z', 'a00', 'a01', 'a02', 'a03', 'a04', 'a05', 'a06', 'a07', 'a08'])
  expect(ranked).toHaveLength(12)
})

test('a window is empty, clipped to the part the ledger keeps, or whole', () => {
  const w = { from: '2026-12-16T00:00:00.000000000Z', to: '2026-12-17T00:00:00.000000000Z' }
  expect([coverOf({ ...w, clipped: false }), coverOf({ ...w, clipped: true }), coverOf({ from: w.to, to: w.to, clipped: true })]).toEqual([{ kind: 'full' }, { kind: 'clipped', from: w.from }, { kind: 'empty' }])
})

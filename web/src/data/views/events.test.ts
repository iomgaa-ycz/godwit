import { expect, test } from 'vitest'
import type { EventImpactFilter, EventsConfig, PoolEvent } from '../contract'
import { callCounts, channelCounts, eventCallsAddress, impactAddress, likeThisAddress, outcomeOf, reachOf, sameConfig, spansOn, subjectOf, toneOf } from './events'

const ID = 'ev-rate_limited-1797400000000-00000000000000000000000000000001'
const base: PoolEvent = { id: ID, kind: 'rate_limited', started_at: '2026-12-17T07:00:00Z', ended_at: null, accounts: ['a', 'b'], models: ['m1', 'm2', 'm3'], account_spans: [], policies: [], projects: [], affected_calls: 0, recovery: 'open', recovers_at: null }

test('the subject is the model for the model kinds and the account for the others, with how many more', () => {
  expect(subjectOf({ ...base, kind: 'upstream_down' })).toEqual({ name: 'm1', more: 2 })
  expect(subjectOf({ ...base, kind: 'slow_first_token' })).toEqual({ name: 'm1', more: 2 })
  for (const kind of ['rate_limited', 'quota_exhausted', 'credential_locked'] as const) expect(subjectOf({ ...base, kind })).toEqual({ name: 'a', more: 1 })
  expect(subjectOf({ ...base, accounts: [], models: [] })).toEqual({ name: '', more: 0 })
})

test('the dot of an event that goes on is amber, and red when it needs a person or a credential is locked; once it is over it is grey whatever it was', () => {
  for (const kind of ['rate_limited', 'quota_exhausted', 'upstream_down', 'slow_first_token'] as const) {
    expect(toneOf({ ...base, kind })).toBe('warn')
    expect(toneOf({ ...base, kind }, ['x'])).toBe('warn')
    expect(toneOf({ ...base, kind }, ['b'])).toBe('bad')
  }
  expect(toneOf({ ...base, kind: 'credential_locked' })).toBe('bad')
  for (const kind of ['rate_limited', 'credential_locked', 'slow_first_token'] as const) expect(toneOf({ ...base, kind, ended_at: '2026-12-17T07:30:00Z' }, ['a'])).toBe('neutral')
})

test('an event needs a person only when one of its accounts is on the list of accounts that need one, whatever its own recovery says', () => {
  expect(outcomeOf({ ...base, ended_at: '2026-12-17T07:30:00Z' }, ['a'])).toEqual({ kind: 'over' })
  expect(outcomeOf(base, ['b'])).toEqual({ kind: 'person' })
  const person: PoolEvent = { ...base, recovery: 'person' }
  const open: PoolEvent = { ...base, recovery: 'open', recovers_at: '2026-12-17T08:13:00Z' }
  expect(outcomeOf(person, [])).toEqual({ kind: 'open', recoversAt: null })
  expect(outcomeOf(open, ['x'])).toEqual({ kind: 'open', recoversAt: Date.parse('2026-12-17T08:13:00Z') })
})

test('the reach counts jobs and calls, only calls without a project, and says nothing for no calls', () => {
  expect(reachOf({ affected_calls: 0, projects: ['alpha'] })).toEqual({ kind: 'none' })
  expect(reachOf({ affected_calls: 5, projects: ['alpha'] })).toEqual({ kind: 'jobs', jobs: 1, calls: 5 })
  expect(reachOf({ affected_calls: 2, projects: [] })).toEqual({ kind: 'calls', calls: 2 })
})

test('calls that ended and calls still going are told apart', () => {
  expect(callCounts({ absorbed: 1, waited: 2, unsaved: 3, other: 4, moved: 5, still_waiting: 6, affected_calls: 21 })).toEqual({ ended: 10, running: 11 })
})

test('an impact group opens the calls page key by key, and a key the page does not know is not written', () => {
  const full: EventImpactFilter = { event: ID, event_impact: 'unsaved', project: 'none', policy: 'online', code: 'retry_exhausted', code_missing: 'true', period: 'all', segment: 'running' }
  expect(impactAddress(full)).toEqual({ event: ID, event_impact: 'unsaved', project: 'none', policy: 'online', code: 'retry_exhausted', code_missing: 1, period: 'all', result: 'running' })
  expect(impactAddress({ event: ID, event_impact: 'absorbed', project: 'alpha', policy: 'standard', period: 'all' })).toEqual({ event: ID, event_impact: 'absorbed', project: 'alpha', policy: 'standard', period: 'all' })
  const moved = impactAddress({ event: ID, event_impact: 'moved', project: 'alpha', policy: 'standard', segment: 'running' })
  expect(moved).toEqual({ event: ID, event_impact: 'moved', project: 'alpha', policy: 'standard', result: 'running' })
  for (const k of ['period', 'from', 'to', 'start_time', 'end_time']) expect(moved).not.toHaveProperty(k)
  expect(impactAddress({ ...full, extra: 'x' } as EventImpactFilter)).not.toHaveProperty('extra')
  expect(impactAddress({ ...full, period: undefined, segment: undefined, code: undefined, code_missing: undefined })).not.toHaveProperty('code')
})

test('the calls of an event and the calls like one of them go to the finished list or to the running one', () => {
  expect(eventCallsAddress(ID, false)).toEqual({ event: ID, period: 'all' })
  expect(eventCallsAddress(ID, true)).toEqual({ event: ID, result: 'running' })
  expect(likeThisAddress(ID, 'absorbed')).toEqual({ event: ID, event_impact: 'absorbed', period: 'all' })
  expect(likeThisAddress(ID, 'still_waiting')).toEqual({ event: ID, event_impact: 'still_waiting', result: 'running' })
})

const WIN = { from: '2026-12-16T08:00:00Z', to: '2026-12-17T08:00:00Z' }
const span = (account: string, channel: PoolEvent['account_spans'][number]['channel'], a: string, b: string | null) => ({ account, channel, started_at: a, ended_at: b })

test('only the account\'s own spans that touch the window are taken, one that goes on to its end and one that began before it too', () => {
  const ev: PoolEvent[] = [
    { ...base, id: 'e1', account_spans: [span('a', 'breaker', '2026-12-17T02:00:00Z', '2026-12-17T04:00:00Z'), span('b', 'cooldown', '2026-12-17T03:00:00Z', null)] },
    { ...base, id: 'e2', account_spans: [span('a', 'cooldown', '2026-12-17T07:00:00Z', null), span('a', 'credential', '2026-12-15T00:00:00Z', '2026-12-16T12:00:00Z'), span('a', 'cooldown', '2026-12-10T00:00:00Z', '2026-12-11T00:00:00Z'), span('a', 'cooldown', '2026-12-18T00:00:00Z', null)] },
  ]
  expect(spansOn(ev, 'a', WIN).map((s) => [s.channel, s.from.slice(5, 16), s.to?.slice(5, 16) ?? null, s.event.id])).toEqual([
    ['cooldown', '12-17T07:00', null, 'e2'],
    ['breaker', '12-17T02:00', '12-17T04:00', 'e1'],
    ['credential', '12-15T00:00', '12-16T12:00', 'e2'],
  ])
  expect(spansOn(ev, 'b', WIN)).toHaveLength(1)
  expect(spansOn(ev, 'nobody', WIN)).toEqual([])
  expect(spansOn(ev, 'a', { from: WIN.to, to: WIN.from })).toEqual([])
})

test('the spans of an account list newest first, equal starts by event, and are counted by channel', () => {
  const e1: PoolEvent = { ...base, id: 'e1', account_spans: [span('a', 'cooldown', '2026-12-17T01:00:00Z', null)] }
  const e2: PoolEvent = { ...base, id: 'e2', account_spans: [span('a', 'breaker', '2026-12-17T05:00:00Z', '2026-12-17T06:00:00Z'), span('b', 'cooldown', '2026-12-17T05:00:00Z', null)] }
  const e3: PoolEvent = { ...base, id: 'e3', account_spans: [span('a', 'cooldown', '2026-12-17T05:00:00Z', null)] }
  const spans = spansOn([e1, e2, e3], 'a', WIN)
  expect(spans.map((s) => s.event.id)).toEqual(['e3', 'e2', 'e1'])
  expect(channelCounts(spans)).toEqual([{ channel: 'cooldown', n: 2 }, { channel: 'breaker', n: 1 }])
})

const CONFIG: EventsConfig = { slow_first_token: { enabled: true, threshold: '30s' }, merge_gap: '5m', running: true, budget: { records: 1, fragments: 2, associations: 3, summaries: 4, inflight: 5, detail_items: 6, edges: 7, hits: 8, groups: 9, output_bytes: 10 } }

test('two configs are the same when every key is, whatever object holds it', () => {
  expect(sameConfig(CONFIG, structuredClone(CONFIG))).toBe(true)
  const changed = structuredClone(CONFIG)
  changed.budget.hits = 9
  expect(sameConfig(CONFIG, changed)).toBe(false)
  const off = structuredClone(CONFIG)
  off.slow_first_token.enabled = false
  expect(sameConfig(CONFIG, off)).toBe(false)
})

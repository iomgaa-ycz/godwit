import { expect, test } from 'vitest'
import type { CallsStatsView, StatsGroup } from '../contract'
import { statsAnswer } from '../../mock/contract/calls'
import { foldProjects, nowOf, projectRows, refusedKeys } from './home'

const sample = statsAnswer({ period: '7d', dimension: 'project' })
const group = (key: string | null, calls: number, outcomes: Record<string, number> = {}): StatsGroup => ({ ...(sample.total as unknown as StatsGroup), key, calls, outcomes, buckets: [] })
const view = (groups: StatsGroup[]): CallsStatsView => ({ ...sample, groups })

test('the no-project row counts every call of the group, refused ones included', () => {
  const rows = projectRows(view([group('none', 5, { refused: 3, success: 2 })]), [])
  expect(rows).toHaveLength(1)
  expect(rows[0]).toMatchObject({ name: null, calls: 5, refused: 3, running: null })
})

test('a group made only of refusals stays out of the table', () => {
  const rows = projectRows(view([group('ghost', 4, { refused: 4 }), group('alpha', 2, { success: 2 })]), [])
  expect(rows.map((r) => r.name)).toEqual(['alpha'])
})

test('a project running now with no calls in the window still has a row, marked as running', () => {
  const rows = projectRows(view([group('alpha', 2, { success: 2 })]), ['alpha', 'beta'])
  expect(rows.map((r) => [r.name, r.calls, r.running])).toEqual([['alpha', 2, true], ['beta', 0, true]])
})

test('a row carries the failures its calls were kept from; a project without calls has none', () => {
  const rows = projectRows(view([{ ...group('alpha', 2), blocked_failures: 31 }]), ['beta'], ['gamma'])
  expect(rows.map((r) => [r.name, r.blocked_failures])).toEqual([['alpha', 31], ['beta', 0], ['gamma', 0]])
})

test('every row has all the buckets of the window, so the trends of two projects show the same days', () => {
  const rows = projectRows(view([{ ...group('alpha', 2), buckets: (sample.groups?.[0].buckets ?? []).slice(0, 2) }]), ['beta'], ['gamma'])
  const days = rows.map((r) => r.buckets.map((b) => b.from))
  expect(days[0].length).toBeGreaterThan(6)
  expect([days[1], days[2]]).toEqual([days[0], days[0]])
  expect(rows.map((r) => r.buckets.filter((b) => b.calls > 0).length)).toEqual([2, 0, 0])
})

test('rows are ordered by calls, then by name', () => {
  const rows = projectRows(view([group('b', 2), group('a', 2), group('c', 9)]), [])
  expect(rows.map((r) => r.name)).toEqual(['c', 'a', 'b'])
})

test('the table opens with its first rows and every running project wherever it stands; the fold counts the rest and those with lost calls', () => {
  const lost = (n: number) => ({ ...(sample.total as unknown as StatsGroup).segments, not_recovered: n })
  const rows = projectRows(view(['a', 'b', 'c', 'd', 'e'].map((k, i) => ({ ...group(k, 9 - i), segments: lost(i === 3 ? 1 : 0) }))), ['e'])
  const names = (max: number) => foldProjects(rows, max).shown.map((r) => r.name)
  expect(names(5)).toEqual(['a', 'b', 'c', 'd', 'e'])
  expect(foldProjects(rows, 5)).toMatchObject({ hidden: 0, lossy: 0 })
  expect(names(2)).toEqual(['a', 'b', 'e'])
  expect(foldProjects(rows, 2)).toMatchObject({ hidden: 2, lossy: 1 })
})

test('the refused keys are listed most calls first, an unknown key stays null, and each names the period of the answer, a hand-made span none', () => {
  const answer = view([group('k1', 1), group(null, 5), group('k2', 5), group('k3', 0)])
  expect(refusedKeys(answer).map((g) => [g.key, g.calls, g.period])).toEqual([[null, 5, '7d'], ['k2', 5, '7d'], ['k1', 1, '7d']])
  const span = { start_time: '2026-12-15T00:00:00.000Z', end_time: '2026-12-16T00:00:00.000Z' }
  for (const [q, period] of [[{ period: 'last:24h' }, 'last:24h'], [span, null]] as const) expect(refusedKeys({ ...answer, window: statsAnswer({ ...q, dimension: 'key_id' }).window }).map((g) => g.period)).toEqual([period, period, period])
})

test('the now line reads the status as it is', () => {
  const status = { accounts: { callable: 4, total: 12, needs_person: ['a', 'b'] }, in_flight: 6, queued: 1, models_without_callable: ['m'] }
  expect(nowOf(status as never)).toEqual({ callable: 4, total: 12, inFlight: 6, queued: 1, needsPerson: 2, withoutCallable: 1 })
})

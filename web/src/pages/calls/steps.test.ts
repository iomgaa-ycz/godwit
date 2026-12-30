import { expect, test } from 'vitest'
import type { CallAttemptRecord, CallDetail, CallPathItem } from '../../data'
import { attemptSpans, axisOf, axisTicks, endOf, numbersOf, stepsOf, timeOf, type AttemptStep, type Span, type Step } from './steps'

const T0 = Date.parse('2026-12-22T05:00:00.000Z')
const iso = (ms: number): string => new Date(T0 + ms).toISOString()
const YEAR_ONE = '0001-01-01T00:00:00Z'
const S = 1_000
const MIN = 60 * S

type Attempt = Extract<CallPathItem, { kind: 'attempt' }>
type Wait = Extract<CallPathItem, { kind: 'wait' }>
const tried = (from: number | string, over: Partial<Attempt> = {}): Attempt => {
  const at = typeof from === 'number' ? iso(from) : from
  return { kind: 'attempt', from: at, to: at, count: 1, account: 'a', model: 'm', status: 429, category: 'transient', marks: ['pushback'], effect: null, next: 'new_round', ...over }
}
const answered = (from: number, over: Partial<Attempt> = {}): Attempt => tried(from, { status: null, category: null, marks: [], next: 'answered', ...over })
const waited = (from: number, duration_ms: number | null, stage: Wait['stage'] = 'round'): Wait => ({ kind: 'wait', stage, account: null, start: iso(from), duration_ms })
const skipped: CallPathItem = { kind: 'skip', round: 1, reason: 'cooling', cause: null, until: null, count: 1, accounts: ['b'] }

const record = (seq: number, at: number | null, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => ({
  seq,
  round: 1,
  continues: 0,
  reasks: 0,
  sub: false,
  sent: true,
  probe: false,
  account: 'a',
  adapter: 'openai-compat',
  model: 'm',
  upstream_model: null,
  admission: 'immediate',
  stop_reason: null,
  category: 'transient',
  breaker: null,
  judge: null,
  status: 429,
  start: at === null ? null : iso(at),
  end: 'failure',
  next: 'new_round',
  marks: ['pushback'],
  cooled: null,
  usage: {},
  cost_micros: null,
  list_cost_micros: null,
  price_source: null,
  admission_wait_ms: 0,
  first_event_ms: null,
  generation_ms: 0,
  error: null,
  request_id: null,
  ...over,
})

type Path = Parameters<typeof stepsOf>[0]
const call = (attempt_path: CallPathItem[] | null, attempt_records: CallAttemptRecord[] | null, over: Partial<Path> = {}): Path => ({
  attempt_path,
  attempt_records,
  started_at: iso(0),
  ended_at: iso(60 * MIN),
  snapshot_at: iso(90 * MIN),
  segment: 'recovered',
  omitted_attempts: 0,
  ...over,
})
const attempts = (steps: Step[]): AttemptStep[] => steps.filter((s) => s.kind === 'attempt')
const stretch = (s: Span | null): [number, number, boolean] | null => s && [s.from - T0, s.to - T0, s.exact]

test('the rows keep the path in its own order, and a call without a path has none', () => {
  const steps = stepsOf(call([tried(0), waited(2 * S, 5, 'admission'), skipped, answered(3 * S)], null))
  expect(steps.map((s) => s.kind)).toEqual(['attempt', 'wait', 'skip', 'attempt'])
  expect(steps[2]).not.toHaveProperty('span')
  expect(stepsOf(call(null, null))).toEqual([])
})

test('an attempt whose start is not known keeps its row and its number and has no stretch on the axis', () => {
  const [step] = attempts(stepsOf(call([tried(YEAR_ONE)], [record(1, null)])))
  expect(numbersOf(step)).toEqual([1, 1])
  expect(step.span).toBeNull()
  expect(attemptSpans(step)).toEqual([])
  expect([timeOf(YEAR_ONE), timeOf(null), timeOf('')]).toEqual([null, null, null])
})

test('a row holds the records of its own attempts, in whatever order the record lists them', () => {
  const steps = attempts(stepsOf(call([tried(0, { count: 2, to: iso(1 * S), next: 'next_candidate' }), tried(2 * S, { account: 'b', status: 500 })], [record(3, 2 * S, { account: 'b', status: 500 }), record(2, 1 * S), record(1, 0)])))
  expect(steps.map((s) => s.tries.map((x) => x.record.seq))).toEqual([[1, 2], [3]])
  expect(steps.map(numbersOf)).toEqual([[1, 2], [3, 3]])
})

test('records that do not fit the path are given to no row: another number of them, another account, another start', () => {
  const seqs = (path: CallPathItem[], records: CallAttemptRecord[]) => attempts(stepsOf(call(path, records))).map((s) => s.tries.map((x) => x.record.seq))
  const path = [tried(0, { status: 500 }), tried(5 * S, { account: 'b' })]
  expect(seqs(path, [record(1, 0)])).toEqual([[], []])
  expect(seqs(path, [record(1, 0), record(2, 5 * S)])).toEqual([[1], []])
  expect(seqs(path, [record(1, 1 * S), record(2, 5 * S, { account: 'b' })])).toEqual([[], [2]])
  const [bare] = attempts(stepsOf(call(path, null)))
  expect(numbersOf(bare)).toBeNull()
  expect(attemptSpans(bare)).toEqual([bare.span])
})

test('an attempt is as long as it was measured; without a first event the next step bounds it, and it says so', () => {
  const path = [tried(0, { status: 500 }), waited(2 * S, 3 * S), answered(5 * S, { account: 'b' })]
  const [first, last] = attempts(stepsOf(call(path, [record(1, 0), record(2, 5 * S, { account: 'b', round: 2, end: 'success', first_event_ms: 400, generation_ms: 600 })])))
  expect(stretch(first.span)).toEqual([0, 2 * S, false])
  expect(stretch(last.span)).toEqual([5 * S, 6 * S, true])
})

test('an attempt still running and a wait still open last until the call was read', () => {
  const running = { ended_at: null, segment: null, snapshot_at: iso(9 * S) }
  const [attempt] = attempts(stepsOf(call([tried(1 * S, { status: null, category: null, marks: [], next: null })], [record(1, 1 * S, { end: null, first_event_ms: 300, generation_ms: 100 })], running)))
  expect(attempt.live).toBe(true)
  expect(stretch(attempt.span)).toEqual([1 * S, 9 * S, true])
  const [wait] = stepsOf(call([waited(4 * S, null, 'admission')], [], running))
  expect(wait).toMatchObject({ kind: 'wait', live: true, span: { from: T0 + 4 * S, to: T0 + 9 * S } })
  expect(endOf({ started_at: iso(0), ended_at: null, snapshot_at: iso(9 * S) }) - T0).toBe(9 * S)
})

test('one account failing alike round after round is one row that keeps every wait between', () => {
  const path = [tried(0), waited(1 * S, 10 * S), tried(11 * S), waited(12 * S, 20 * S), tried(32 * S, { next: 'ended' })]
  const steps = stepsOf(call(path, [record(1, 0), record(2, 11 * S, { round: 2 }), record(3, 32 * S, { round: 3 })], { segment: 'not_recovered', ended_at: iso(33 * S) }))
  expect(steps).toHaveLength(1)
  const [row] = attempts(steps)
  expect(row).toMatchObject({ count: 3, accounts: ['a'], failed: true, last: true })
  expect(row.item.next).toBe('ended')
  expect(row.waits.map(stretch)).toEqual([[1 * S, 11 * S, true], [12 * S, 32 * S, true]])
  expect(stretch(row.span)).toEqual([0, 33 * S, false])
})

test('the accounts of one round that all failed alike are one row, and the next round starts another', () => {
  const next = { next: 'next_candidate' as const }
  const path = [tried(0, next), tried(1 * S, { ...next, account: 'b' }), tried(2 * S, { account: 'c' }), waited(3 * S, 10 * S), tried(13 * S, { ...next, account: 'b' })]
  const records = [record(1, 0), record(2, 1 * S, { account: 'b' }), record(3, 2 * S, { account: 'c' }), record(4, 13 * S, { account: 'b', round: 2 })]
  const steps = stepsOf(call(path, records))
  expect(steps.map((s) => s.kind)).toEqual(['attempt', 'wait', 'attempt'])
  expect(attempts(steps).map((s) => s.accounts)).toEqual([['a', 'b', 'c'], ['b']])
})

test('attempts stay apart over a wait for a place, a skip, another failure, an attempt left out, or an answer', () => {
  const apart = (path: CallPathItem[], records: CallAttemptRecord[]) => attempts(stepsOf(call(path, records))).length
  const pair = [record(1, 0), record(2, 9 * S, { round: 2 })]
  expect(apart([tried(0), waited(1 * S, 8 * S), tried(9 * S)], pair)).toBe(1)
  expect(apart([tried(0), waited(1 * S, 8 * S, 'admission'), tried(9 * S)], pair)).toBe(2)
  expect(apart([tried(0), skipped, tried(9 * S)], pair)).toBe(2)
  expect(apart([tried(0), waited(1 * S, 8 * S), tried(9 * S, { status: 503 })], pair)).toBe(2)
  expect(apart([tried(0), waited(1 * S, 8 * S), tried(9 * S, { effect: { breaker: 'opened', cooldown: null } })], pair)).toBe(2)
  expect(apart([tried(0), waited(1 * S, 8 * S), tried(9 * S)], [record(1, 0), record(7, 9 * S, { round: 2 })])).toBe(2)
  expect(apart([tried(0), waited(1 * S, 8 * S), answered(9 * S)], pair)).toBe(2)
  expect(apart([tried(0), waited(1 * S, 8 * S), tried(9 * S)], [])).toBe(2)
})

const long: Pick<CallDetail, 'attempt_path' | 'attempt_records'> = {
  attempt_path: [tried(0, { status: 500 }), waited(2 * S, 12 * MIN), tried(12 * MIN + 2 * S, { account: 'b' }), waited(12 * MIN + 4 * S, 4 * MIN), answered(16 * MIN + 4 * S)],
  attempt_records: [record(1, 0), record(2, 12 * MIN + 2 * S, { account: 'b', round: 2 }), record(3, 16 * MIN + 4 * S, { round: 3, end: 'success', first_event_ms: 500, generation_ms: 1_500 })],
}
const END = 16 * MIN + 6 * S

test('the axis is to scale while no wait is very long', () => {
  const steps = stepsOf(call([tried(0, { status: 500 }), waited(2 * S, 6 * S), answered(8 * S)], [record(1, 0), record(2, 8 * S, { round: 2, first_event_ms: 1 * S, generation_ms: 1 * S })]))
  const axis = axisOf(T0, T0 + 10 * S, steps)
  expect(axis.cuts).toBe(false)
  for (const t of [0, 2, 5, 8, 10]) expect(axis.at(T0 + t * S)).toBeCloseTo(t / 10, 10)
})

test('beside a very long wait the short attempts stay visible, and a longer wait never looks shorter', () => {
  const steps = stepsOf(call(long.attempt_path, long.attempt_records))
  const axis = axisOf(T0, T0 + END, steps)
  const width = (s: Span): number => axis.at(s.to) - axis.at(s.from)
  const waits = steps.flatMap((s) => (s.kind === 'wait' && s.span ? [s.span] : []))
  expect(axis.cuts).toBe(true)
  expect(waits.map((w) => axis.cut(w))).toEqual([true, true])
  expect(width(waits[0])).toBeGreaterThan(width(waits[1]))
  for (const s of attempts(steps).flatMap(attemptSpans)) {
    expect(axis.cut(s)).toBe(false)
    expect(width(s)).toBeGreaterThan(0.015)
    expect(width(s)).toBeGreaterThan((5 * (s.to - s.from)) / END)
  }
  const marks = Array.from({ length: 200 }, (_, i) => axis.at(T0 + (i / 199) * END))
  expect(marks[0]).toBe(0)
  expect(marks.at(-1)).toBe(1)
  expect(marks.every((x, i) => i === 0 || x > marks[i - 1])).toBe(true)
})

test('the reader can have the same axis at true scale', () => {
  const axis = axisOf(T0, T0 + END, stepsOf(call(long.attempt_path, long.attempt_records)), true)
  expect(axis.cuts).toBe(false)
  expect(axis.at(T0 + END / 4)).toBeCloseTo(0.25, 10)
})

test('an axis to scale has five round marks at most, all of them before its end', () => {
  expect(axisTicks(10 * S)).toEqual([2 * S, 4 * S, 6 * S, 8 * S])
  for (const length of [50, 730, 1_900, 7 * S, 59 * S, 61 * S, 17 * MIN, 3_700 * S, 26 * 60 * MIN]) {
    const ticks = axisTicks(length)
    expect(ticks.length, String(length)).toBeLessThanOrEqual(5)
    expect(ticks.every((t) => t > 0 && t < length), String(length)).toBe(true)
  }
})

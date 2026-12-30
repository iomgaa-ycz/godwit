import { expect, test } from 'vitest'
import type { CallAttemptRecord, CallDetail, CallPathItem } from '../../data'
import { partsOf, PHASES, stretchesOf, wholePct, type Part } from './phases'
import { stepsOf, type AttemptStep } from './steps'

const T0 = Date.parse('2026-12-22T05:00:00.000Z')
const iso = (ms: number): string => new Date(T0 + ms).toISOString()

type Attempt = Extract<CallPathItem, { kind: 'attempt' }>
type Wait = Extract<CallPathItem, { kind: 'wait' }>
const failed = (from: number, over: Partial<Attempt> = {}): Attempt => ({ kind: 'attempt', from: iso(from), to: iso(from), count: 1, account: 'a', model: 'm', status: 502, category: 'transient', marks: [], effect: null, next: 'new_round', ...over })
const answered = (from: number, over: Partial<Attempt> = {}): Attempt => failed(from, { status: null, category: null, next: 'answered', ...over })
const waited = (from: number, duration_ms: number | null, stage: Wait['stage'] = 'round'): Wait => ({ kind: 'wait', stage, account: null, start: iso(from), duration_ms })
const record = (seq: number, at: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => ({
  seq, round: seq, continues: 0, reasks: 0, sub: false, sent: true, probe: false, account: 'a', adapter: 'openai-compat', model: 'm', upstream_model: null, admission: 'immediate', stop_reason: null, category: 'transient', breaker: null, judge: null, status: 502,
  start: iso(at), end: 'failure', next: 'new_round', marks: [], cooled: null, usage: {}, cost_micros: null, list_cost_micros: null, price_source: null, admission_wait_ms: 0, first_event_ms: null, generation_ms: 0, error: null, request_id: null, ...over,
})
const answer = (seq: number, at: number, first: number | null, writing: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => record(seq, at, { status: null, category: null, end: 'success', next: 'answered', first_event_ms: first, generation_ms: writing, ...over })

const parts = (path: CallPathItem[], records: CallAttemptRecord[], end: number, over: Partial<CallDetail> = {}): Part[] =>
  partsOf(stepsOf({ attempt_path: path, attempt_records: records, started_at: iso(0), ended_at: iso(end), snapshot_at: iso(end), segment: 'recovered', omitted_attempts: 0, ...over }), T0, T0 + end)
const said = (list: Part[]) => list.map((p) => [p.phase, p.ms])

test('a rescued call is told in the order of the bar: the wait, the failure, the queue, the first token, the writing, and they add up', () => {
  const path = [failed(0), waited(1_000, 20_000), waited(21_000, 4_000, 'admission'), answered(25_000)]
  const list = parts(path, [record(1, 0, { first_event_ms: 1_000 }), answer(2, 25_000, 2_000, 13_000, { admission_wait_ms: 4_000 })], 40_000)
  expect(said(list)).toEqual([['wait', 20_000], ['failed', 1_000], ['queue', 4_000], ['first', 2_000], ['stream', 13_000]])
  expect(list.reduce((sum, p) => sum + p.ms, 0)).toBe(40_000)
  expect(list.every((p) => p.exact)).toBe(true)
})

test('the time an attempt stood in line counts once, whether the record kept that wait or left it out', () => {
  const kept = parts([waited(0, 4_000, 'admission'), answered(4_000)], [answer(1, 4_000, 1_000, 5_000, { admission_wait_ms: 4_000 })], 10_000)
  const left = parts([answered(4_000)], [answer(1, 4_000, 1_000, 5_000, { admission_wait_ms: 4_000 })], 10_000)
  expect(said(kept)).toEqual([['queue', 4_000], ['first', 1_000], ['stream', 5_000]])
  expect(said(left)).toEqual(said(kept))
})

test('every stage of a wait is either a place in line or a wait for the upstream', () => {
  const stages: Wait['stage'][] = ['admission', 'rpm', 'project', 'round', 'quota_restore', 'continuation']
  const list = parts([...stages.map((s, i) => waited(i * 1_000, 1_000, s)), answered(6_000)], [answer(1, 6_000, 4_000, 0)], 10_000)
  expect(said(list)).toEqual([['wait', 3_000], ['queue', 3_000], ['first', 4_000]])
})

test('failures that share a row keep the waits between them apart from their own time', () => {
  const path = [failed(0), waited(1_000, 10_000), failed(11_000), waited(12_000, 20_000), failed(32_000, { next: 'ended' })]
  const records = [1, 2, 3].map((seq, i) => record(seq, [0, 11_000, 32_000][i], { first_event_ms: 1_000 }))
  expect(said(parts(path, records, 33_000, { segment: 'not_recovered' }))).toEqual([['wait', 30_000], ['failed', 3_000]])
})

test('a failure whose end the record does not give makes its part a bound, and only its part', () => {
  const list = parts([failed(0), answered(2_000)], [record(1, 0), answer(2, 2_000, 1_000, 2_000)], 5_000)
  expect(list.map((p) => [p.phase, p.exact])).toEqual([['failed', false], ['first', true], ['stream', true]])
})

test('an answer sent whole, or an attempt stopped before its first token, was the wait for it and no writing', () => {
  expect(said(parts([answered(0)], [answer(1, 0, 900, 0)], 900))).toEqual([['first', 900]])
  expect(said(parts([failed(0, { status: null, category: null, next: 'ended' })], [record(1, 0, { status: null, category: null, end: 'stopped', next: 'ended' })], 60_000, { segment: 'other' }))).toEqual([['first', 60_000]])
})

test('a call still under way is told up to the moment it was read', () => {
  const running = { ended_at: null, segment: null }
  expect(said(parts([failed(0), waited(1_000, null)], [record(1, 0, { first_event_ms: 1_000 })], 50_000, running))).toEqual([['wait', 49_000], ['failed', 1_000]])
  expect(said(parts([answered(0, { next: null })], [record(1, 0, { status: null, category: null, end: null, next: null })], 8_000, running))).toEqual([['first', 8_000]])
})

test('what no step covers is named from one percent on; a call without a step on the axis has no parts', () => {
  expect(said(parts([answered(500)], [answer(1, 500, 1_000, 8_500)], 10_000))).toEqual([['first', 1_000], ['stream', 8_500], ['rest', 500]])
  expect(said(parts([answered(50)], [answer(1, 50, 1_000, 8_950)], 10_000))).toEqual([['first', 1_000], ['stream', 8_950]])
  expect(parts([], [], 10_000)).toEqual([])
  expect(parts([failed(0)], [record(1, 0, { end: 'internal_error', category: null })].map((r) => ({ ...r, status: null })), 0)).toEqual([])
})

test('an attempt the gateway itself broke off is neither a failure of the upstream nor an answer', () => {
  const [step] = stepsOf({ attempt_path: [answered(0, { next: 'ended' })], attempt_records: [answer(1, 0, null, 0, { end: 'internal_error', next: 'ended' })], started_at: iso(0), ended_at: iso(1_000), snapshot_at: iso(1_000), segment: 'not_recovered', omitted_attempts: 0 }) as AttemptStep[]
  expect(stretchesOf(step).flat().map((s) => s.phase)).toEqual(['rest'])
})

test('a share is a whole percent; less than one says so, and only all of it is 100%', () => {
  expect([0.004, 0.01, 0.0549, 0.918, 0.992, 1].map(wholePct)).toEqual(['<1%', '1%', '5%', '92%', '>99%', '100%'])
  expect(new Set(PHASES).size).toBe(PHASES.length)
})

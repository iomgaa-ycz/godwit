import { expect, test } from 'vitest'
import type { CallAttemptRecord, CallPathItem } from '../contract'
import { callAnswer } from '../../mock/contract/calls'
import { deadlineOf, failureWord, isFailedAttempt, isQueueWait, lastFailureIndex, lastUpstreamError, omittedOf, parseReference } from './call'

const base = callAnswer('100007').attempt_records?.[0] as CallAttemptRecord
const record = (seq: number, over: Partial<CallAttemptRecord> = {}): CallAttemptRecord => ({ ...base, seq, end: 'failure', error: null, ...over })

test('the upstream error is the one of the attempt with the highest sequence number, wherever it sits in the array', () => {
  const attempt_records = [record(3, { error: 'third' }), record(1, { error: 'first' }), record(2, { error: 'second' })]
  expect(lastUpstreamError({ attempt_records })).toBe('third')
})

test('no upstream error is shown when the last attempt got none, even if an earlier one did', () => {
  expect(lastUpstreamError({ attempt_records: [record(1, { error: 'early' }), record(2, { error: null })] })).toBeNull()
  expect(lastUpstreamError({ attempt_records: [record(1, { error: 'early' }), record(2, { error: '' })] })).toBeNull()
})

test('an internal error ending has no upstream error to show, and a call with no records has none either', () => {
  expect(lastUpstreamError({ attempt_records: [record(1, { end: 'internal_error', error: 'boom' })] })).toBeNull()
  expect(lastUpstreamError({ attempt_records: [] })).toBeNull()
  expect(lastUpstreamError({ attempt_records: null })).toBeNull()
})

test('an error text is returned whole and unchanged, markup included', () => {
  const text = '<script>alert(1)</script> &amp; ' + 'x'.repeat(5000)
  expect(lastUpstreamError({ attempt_records: [record(1, { error: text })] })).toBe(text)
})

test('the deadline is said in six different ways and none of them is filled in from a default', () => {
  expect(deadlineOf({ deadline_s: 300, deadline_source: 'header' })).toEqual({ kind: 'seconds', seconds: 300, source: 'header' })
  expect(deadlineOf({ deadline_s: null, deadline_source: 'policy' })).toEqual({ kind: 'none_by_policy' })
  expect(deadlineOf({ deadline_s: null, deadline_source: 'header' })).toEqual({ kind: 'header_without_seconds' })
  expect(deadlineOf({ deadline_s: null, deadline_source: 'kind' })).toEqual({ kind: 'kind_default' })
  expect(deadlineOf({ deadline_s: null, deadline_source: null })).toEqual({ kind: 'unrecorded' })
  expect(deadlineOf({ deadline_s: null, deadline_source: 'project' })).toEqual({ kind: 'none_by_project' })
  expect(deadlineOf({ deadline_s: 7, deadline_source: 'project' })).toEqual({ kind: 'seconds', seconds: 7, source: 'project' })
})

test('what the record left out is reported even when the summaries are missing', () => {
  expect(omittedOf({ omitted_attempts: 2, omitted_waits: null, omitted_skips: 0 })).toEqual({ attempts: 2, waits: 0, skips: 0 })
  expect(omittedOf({ omitted_attempts: null, omitted_waits: null, omitted_skips: null })).toBeNull()
  expect(omittedOf({ omitted_attempts: 0, omitted_waits: 0, omitted_skips: 0 })).toBeNull()
})

test('a failure is named by the mark that says more than its category, else by the category', () => {
  expect(failureWord({ category: 'transient', marks: ['pushback', 'skip_adapter'] })).toBe('pushback_429')
  expect(failureWord({ category: 'transient', marks: ['unreached'] })).toBe('unreached')
  expect(failureWord({ category: 'transient', marks: ['empty_reply'] })).toBe('empty_reply')
  expect(failureWord({ category: 'result_invalid', marks: ['refused'] })).toBe('result_invalid')
  expect(failureWord({ category: 'source_dead', marks: [] })).toBe('source_dead')
  expect(failureWord({ category: null, marks: [] })).toBeNull()
})

test('only admission and request-rate waits are places in a line', () => {
  expect(['admission', 'rpm'].every(isQueueWait)).toBe(true)
  expect(['upstream', 'timer', 'rate_limit'].some(isQueueWait)).toBe(false)
})

test('a call reference is an id, alone or with the process start in nine digits', () => {
  expect(parseReference('  100007 ')).toEqual({ ok: true, id: '100007' })
  expect(parseReference('7@2026-12-16T01:00:00.123456789Z')).toEqual({ ok: true, id: '7', process: '2026-12-16T01:00:00.123456789Z' })
  for (const bad of ['', 'abc', '1e3', '7@', '7@2026-12-16T01:00:00.123Z', '7@a@b', '1'.repeat(33), '１２３']) expect(parseReference(bad).ok, bad).toBe(false)
  expect(parseReference('1'.repeat(32)).ok).toBe(true)
})

type Attempt = Extract<CallPathItem, { kind: 'attempt' }>
const attempt = (over: Partial<Attempt> = {}): CallPathItem => ({ kind: 'attempt', from: '2026-12-16T01:00:00.000000000Z', account: 'a1', count: 1, status: 504, category: null, marks: [], next: null, ...over }) as CallPathItem
const failedOne = attempt({ category: 'transient' })
const wait = { kind: 'wait', stage: 'admission', start: '2026-12-16T01:00:00.000000000Z', duration_ms: 5 } as CallPathItem

test('an attempt is failed when the record gives it a category or a mark, and not by its status', () => {
  expect(isFailedAttempt(failedOne as Attempt)).toBe(true)
  expect(isFailedAttempt(attempt({ marks: ['stalled'] as never }) as Attempt)).toBe(true)
  expect(isFailedAttempt(attempt({ status: 504 }) as Attempt)).toBe(false)
  expect(isFailedAttempt(attempt({ status: null }) as Attempt)).toBe(false)
})

test('the last failure is the last failed attempt of a call that was not recovered, and none for any other result', () => {
  const path = [failedOne, wait, failedOne, attempt(), wait]
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: path, omitted_attempts: 0 })).toBe(2)
  expect(lastFailureIndex({ segment: 'recovered', attempt_path: path, omitted_attempts: 0 })).toBe(-1)
  expect(lastFailureIndex({ segment: null, attempt_path: path, omitted_attempts: 0 })).toBe(-1)
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: null, omitted_attempts: null })).toBe(-1)
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: [wait], omitted_attempts: 0 })).toBe(-1)
})

test('when attempts were left out and the last kept one did not fail, the record cannot say which failure was last', () => {
  const path = [failedOne, attempt()]
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: path, omitted_attempts: 3 })).toBe(-1)
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: [attempt(), failedOne], omitted_attempts: 3 })).toBe(1)
})

test('an omitted count the record does not give is not read as none: the last failure is not guessed', () => {
  expect(lastFailureIndex({ segment: 'not_recovered', attempt_path: [failedOne, attempt()], omitted_attempts: null })).toBe(-1)
})

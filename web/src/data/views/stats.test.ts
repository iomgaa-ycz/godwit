import { expect, test } from 'vitest'
import type { StatsBucket } from '../contract'
import { fillBuckets, firstBucketStart, GO_ZERO_MS, nineOf, segmentsOf, segmentTotal, waitCell } from './stats'

const bucket = (from: string, to: string, calls: number): StatsBucket => ({ from, to, calls, segments: { first_try: calls, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 }, cost_micros: null, list_cost_micros: null })
const HOUR = 3_600_000
const DAY = 86_400_000

test('the five segments are kept apart and add up to the calls', () => {
  const s = segmentsOf({ segments: { first_try: 5, recovered: 3, not_recovered: 2, other: 7, undetermined: 11 } })
  expect(s).toEqual({ first_try: 5, recovered: 3, undetermined: 11, not_recovered: 2, other: 7 })
  expect(segmentTotal(s)).toBe(28)
})

test('buckets between the non-empty ones are made with zero calls, ends keep nine digits', () => {
  const window = { from: '2030-01-01T00:10:00.000000000Z', to: '2030-01-01T03:00:00.000000000Z' }
  const filled = fillBuckets(window, HOUR, [bucket('2030-01-01T02:00:00.000000000Z', '2030-01-01T03:00:00.000000000Z', 4), bucket('2030-01-01T00:00:00.000000000Z', '2030-01-01T01:00:00.000000000Z', 2)])
  expect(filled.map((b) => [b.from, b.calls])).toEqual([['2030-01-01T00:00:00.000000000Z', 2], ['2030-01-01T01:00:00.000000000Z', 0], ['2030-01-01T02:00:00.000000000Z', 4]])
  expect(fillBuckets(window, HOUR, []).map((b) => b.calls)).toEqual([0, 0, 0])
})

test('the window is open at its end, down to a nanosecond', () => {
  expect(fillBuckets({ from: '2030-01-01T00:00:00.000000000Z', to: '2030-01-01T02:00:00.000000000Z' }, HOUR, [])).toHaveLength(2)
  expect(fillBuckets({ from: '2030-01-01T00:00:00.000000000Z', to: '2030-01-01T02:00:00.000000001Z' }, HOUR, [])).toHaveLength(3)
})

test.each([
  ['1 minute', 60_000],
  ['10 minutes', 600_000],
  ['1 hour', HOUR],
  ['8 hours', 8 * HOUR],
  ['1 day', DAY],
  ['3 days', 3 * DAY],
  ['7 days', 7 * DAY],
  ['30 days', 30 * DAY],
])('the first bucket of %s starts where Go truncates, counted from the Go zero time, in UTC', (_name, width) => {
  const from = Date.UTC(2030, 5, 15, 13, 47, 21)
  const start = firstBucketStart(from, width)
  expect((start + GO_ZERO_MS) % width).toBe(0)
  expect(start).toBeLessThanOrEqual(from)
  expect(from - start).toBeLessThan(width)
  expect(fillBuckets({ from: nineOf(from), to: nineOf(from + 1) }, width, [])[0]?.from).toBe(nineOf(start))
})

test('the long buckets do not share the phase of the Unix epoch', () => {
  const from = Date.UTC(2030, 5, 15)
  const unix = (w: number) => Math.floor(from / w) * w
  expect([3, 7, 30].filter((d) => firstBucketStart(from, d * DAY) !== unix(d * DAY))).not.toHaveLength(0)
  expect(firstBucketStart(from, DAY)).toBe(unix(DAY))
})

test('a bad answer cannot make an endless fill', () => {
  expect(fillBuckets({ from: '', to: '' }, 0, [])).toEqual([])
  expect(fillBuckets({ from: '2030-01-01T00:00:00.000000000Z', to: '2030-01-01T01:00:00.000000000Z' }, 0, [])).toEqual([])
})

test('a wait that was never made, a quantile that is unknown, a true zero and a partial sample are four different things', () => {
  const m = { waits: { admission: { count: 3, total_ms: 0, median_ms: 0, p95_ms: null, max_ms: 0 } }, waits_partial: true }
  expect(waitCell(m, 'rpm', 'median_ms')).toEqual({ kind: 'never' })
  expect(waitCell(m, 'admission', 'p95_ms')).toEqual({ kind: 'unknown' })
  expect(waitCell(m, 'admission', 'median_ms')).toEqual({ kind: 'ms', ms: 0, partial: true })
  expect(waitCell({ ...m, waits_partial: false }, 'admission', 'median_ms')).toEqual({ kind: 'ms', ms: 0, partial: false })
  expect(waitCell({ waits: undefined, waits_partial: false }, 'admission', 'median_ms')).toEqual({ kind: 'never' })
})

test('buckets align in UTC whatever the local time zone is', () => {
  const was = process.env.TZ
  process.env.TZ = 'Asia/Kolkata'
  try {
    const from = '2030-06-15T22:30:00.000000000Z'
    expect(fillBuckets({ from, to: '2030-06-16T00:30:00.000000000Z' }, DAY, [])[0]?.from).toBe('2030-06-15T00:00:00.000000000Z')
    expect(nineOf(Date.UTC(2030, 0, 1, 20))).toBe('2030-01-01T20:00:00.000000000Z')
  } finally {
    if (was === undefined) delete process.env.TZ
    else process.env.TZ = was
  }
})

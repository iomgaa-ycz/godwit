import { expect, test } from 'vitest'
import type { CallsWindow, PoolEvent, SpanChannel, StatsBucket } from '../contract'
import type { AccountSpan } from './events'
import { busiestOf, hoursOf, type AccountLoad } from './strip'

const MIN = 60_000
const HOUR = 60 * MIN
const NOON = Date.UTC(2026, 11, 17, 12)
const iso = (t: number): string => new Date(t).toISOString().replace('Z', '000000Z')
const win = (from: number, to: number, o: Partial<CallsWindow> = {}): CallsWindow => ({ from: iso(from), to: iso(to), requested_from: null, period: 'last:24h', clipped: false, ...o })
const span = (channel: SpanChannel, from: number, to: number | null): AccountSpan => ({ channel, from: iso(from), to: to === null ? null : iso(to), event: {} as PoolEvent })
const bucket = (at: number, calls: number, lost = 0, width = HOUR): StatsBucket => ({ from: iso(at), to: iso(at + width), calls, segments: { first_try: calls - lost, recovered: 0, not_recovered: lost, other: 0, undetermined: 0 }, cost_micros: null, list_cost_micros: null })
const load = (window: CallsWindow, buckets: StatsBucket[], bucket_ms = HOUR): AccountLoad => ({ window, bucket_ms, buckets })

test('a day on the hour is 24 blocks; one that starts at half past touches 25 clock hours, and its first two are one block, so it is 24 too and loses no time', () => {
  expect(hoursOf([], win(NOON - 24 * HOUR, NOON), null, 24)).toHaveLength(24)
  const half = win(NOON - 23.5 * HOUR, NOON + 0.5 * HOUR)
  const all = hoursOf([], half, null)
  expect([all.length, all[0]?.to, all[24]?.from]).toEqual([25, NOON - 23 * HOUR, NOON])
  const day = hoursOf([], half, null, 24)
  expect(day).toHaveLength(24)
  expect([day[0]?.from, day[0]?.to, day[23]?.from, day[23]?.to]).toEqual([NOON - 23.5 * HOUR, NOON - 22 * HOUR, NOON, NOON + 0.5 * HOUR])
  day.slice(1).forEach((h, i) => expect(h.from).toBe(day[i]?.to))
})

test('an hour is as green as it had calls: from 1, from 10, from 100; none is idle, and the two hours of the first block count together', () => {
  const window = win(NOON - 23.5 * HOUR, NOON + 0.5 * HOUR)
  const hours = hoursOf([], window, load(window, [bucket(NOON - 24 * HOUR, 6), bucket(NOON - 23 * HOUR, 5), bucket(NOON - 22 * HOUR, 9), bucket(NOON - 21 * HOUR, 99), bucket(NOON - 20 * HOUR, 100, 3)]), 24)
  expect(hours.slice(0, 5).map((h) => [h.state, h.calls, h.shade, h.lost])).toEqual([['active', 11, 2, 0], ['active', 9, 1, 0], ['active', 99, 2, 0], ['active', 100, 3, 3], ['idle', 0, 0, 0]])
  expect(busiestOf(hours)?.calls).toBe(100)
  expect(busiestOf(hoursOf([], window, load(window, []), 24))).toBeNull()
})

test('the worst trouble of an hour names it whatever its calls, and it keeps their count: a lock over a breaker over a cooldown, each in every hour it has a part of', () => {
  const window = win(NOON - 6 * HOUR, NOON)
  const hours = hoursOf([span('cooldown', NOON - 5.5 * HOUR, NOON - 2.5 * HOUR), span('breaker', NOON - 4.1 * HOUR, NOON - 4 * HOUR), span('credential', NOON - 0.2 * HOUR, null)], window, load(window, [bucket(NOON - 4 * HOUR, 12, 1), bucket(NOON - 2 * HOUR, 3), bucket(NOON - HOUR, 2)]))
  expect(hours.map((h) => h.state)).toEqual(['cooldown', 'breaker', 'cooldown', 'cooldown', 'active', 'credential'])
  expect([hours[2]?.calls, hours[2]?.lost, hours[5]?.calls]).toEqual([12, 1, 2])
})

test('a span that ends on the hour does not reach into the next one, one of no length still counts in its own, and one that goes on lasts to the end', () => {
  const window = win(NOON - 4 * HOUR, NOON)
  expect(hoursOf([span('cooldown', NOON - 4 * HOUR, NOON - 3 * HOUR), span('breaker', NOON - 2 * HOUR, NOON - 2 * HOUR)], window, null).map((h) => h.state)).toEqual(['cooldown', 'quiet', 'breaker', 'quiet'])
  expect(hoursOf([span('cooldown', NOON - 2 * HOUR, null)], window, null).map((h) => h.state)).toEqual(['quiet', 'quiet', 'cooldown', 'cooldown'])
})

test('a ledger that keeps only part of the day: the hours before its records are none, and its ten-minute buckets add up to hours', () => {
  const kept = win(NOON - 2.5 * HOUR, NOON, { requested_from: iso(NOON - 6 * HOUR), clipped: true })
  const hours = hoursOf([span('cooldown', NOON - 5 * HOUR, NOON - 4 * HOUR)], kept, load(kept, [bucket(NOON - 2.5 * HOUR, 4, 0, 10 * MIN), bucket(NOON - 2 * HOUR - 10 * MIN, 5, 1, 10 * MIN), bucket(NOON - HOUR, 1, 0, 10 * MIN)], 10 * MIN), 24)
  expect(hours.map((h) => [h.state, h.calls])).toEqual([['none', null], ['none', null], ['none', null], ['active', 9], ['idle', 0], ['active', 1]])
  expect([hours[3]?.lost, hours[3]?.from]).toEqual([1, NOON - 3 * HOUR])
})

test('the calls may be kept for less of the day than the events: an hour before the first call on record is none, unless something is known of it', () => {
  const window = win(NOON - 6 * HOUR, NOON)
  const kept = win(NOON - 2.5 * HOUR, NOON, { requested_from: iso(NOON - 6 * HOUR), clipped: true })
  const hours = hoursOf([span('cooldown', NOON - 5 * HOUR, NOON - 4 * HOUR)], window, load(kept, [bucket(NOON - 2 * HOUR, 3)]), 24)
  expect(hours.map((h) => h.state)).toEqual(['none', 'cooldown', 'none', 'idle', 'active', 'idle'])
})

test('without the calls an hour with no trouble is quiet, not idle; an hour the counts do not reach either', () => {
  const window = win(NOON - 3 * HOUR, NOON)
  expect(hoursOf([], window, null).map((h) => [h.state, h.calls])).toEqual(Array(3).fill(['quiet', null]))
  expect(hoursOf([], window, load(win(NOON - 3 * HOUR, NOON - HOUR), [])).map((h) => h.state)).toEqual(['idle', 'idle', 'quiet'])
})

test('a window that ends before it begins has no hours', () => {
  expect(hoursOf([], win(NOON, NOON - HOUR), null, 24)).toEqual([])
})

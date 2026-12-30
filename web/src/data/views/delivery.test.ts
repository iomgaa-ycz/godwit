import { expect, test } from 'vitest'
import type { StatsBucket } from '../contract'
import { deliveryOf, subtractRefusedBuckets } from './stats'

test('deliveryOf excludes refused calls from denominator and other segment', () => {
  const m = deliveryOf({
    calls: 100,
    segments: { first_try: 78, recovered: 8, not_recovered: 6, other: 7, undetermined: 1 },
    outcomes: { success: 86, exhausted: 6, refused: 6, canceled: 1 },
  })
  expect(m.totalCalls).toBe(100)
  expect(m.refused).toBe(6)
  expect(m.accepted).toBe(94)
  expect(m.delivered).toBe(86)
  expect(m.other).toBe(1)
  expect(m.firstTry + m.recovered + m.notRecovered + m.other + m.undetermined).toBe(m.accepted)
  expect(m.rate).toBeCloseTo(86 / 94, 6)
})

test('deliveryOf returns null rate when all calls are refused or zero', () => {
  const onlyRefused = deliveryOf({
    calls: 5,
    segments: { first_try: 0, recovered: 0, not_recovered: 0, other: 5, undetermined: 0 },
    outcomes: { refused: 5 },
  })
  expect(onlyRefused.accepted).toBe(0)
  expect(onlyRefused.other).toBe(0)
  expect(onlyRefused.rate).toBeNull()
})

test('subtractRefusedBuckets subtracts refused counts per matching bucket and clamps at zero', () => {
  const b = (from: string, calls: number, other: number): StatsBucket => ({
    from,
    to: from,
    calls,
    segments: { first_try: calls - other, recovered: 0, not_recovered: 0, other, undetermined: 0 },
    cost_micros: null,
    list_cost_micros: null,
  })
  const base = [b('2026-12-16T00:00:00.000000000Z', 10, 4), b('2026-12-16T01:00:00.000000000Z', 2, 1)]
  const refused = [b('2026-12-16T00:00:00.000000000Z', 3, 3), b('2026-12-16T01:00:00.000000000Z', 5, 5)]
  const out = subtractRefusedBuckets(base, refused)
  expect(out[0].calls).toBe(7)
  expect(out[0].segments.other).toBe(1)
  expect(out[1].calls).toBe(0)
  expect(out[1].segments.other).toBe(0)
})

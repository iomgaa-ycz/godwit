import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { ackRefused, isRefusedAcked, useRefusedAcks, type RefusedAcks, type RefusedGroup } from './refused-ack'

const KEY = 'godwit.refusedAck'
const T1 = '2026-12-16T01:18:00.000Z'
const T2 = '2026-12-16T01:18:00.001Z'
/** The two periods the pages count over, as an answer names them. */
const [DAY, WEEK] = ['last:24h', '7d']
const group = (key: string | null, calls: number, last_call_at: string | null = T1, period: string | null = WEEK): RefusedGroup => ({ key, calls, last_call_at, period })
const stored = (): unknown => JSON.parse(window.localStorage.getItem(KEY) ?? 'null')
/** What another tab does to the storage, and the event this tab gets of it. */
const elsewhere = (value: string | null, key: string | null = KEY) => {
  if (value === null) window.localStorage.removeItem(KEY)
  else window.localStorage.setItem(KEY, value)
  act(() => void window.dispatchEvent(new StorageEvent('storage', { key })))
}
const acks = () => renderHook(() => useRefusedAcks()).result

afterEach(() => {
  vi.restoreAllMocks()
  window.localStorage.clear()
  elsewhere(null, null)
  cleanup()
})

test.each<[string, RefusedGroup, RefusedAcks, boolean]>([
  ['a key without a mark', group('a', 1), {}, false],
  ['the calls that were marked', group('a', 12), { a: { at: T1, calls: 12 } }, true],
  ['a call that ended after the mark', group('a', 12, T2), { a: { at: T1, calls: 12 } }, false],
  ['a later call while the window lost older ones', group('a', 1, T2), { a: { at: T1, calls: 12 } }, false],
  ['one more call at the very moment of the mark', group('a', 13), { a: { at: T1, calls: 12, windows: { [WEEK]: 12 } } }, false],
  ['one more call at that moment in a day that had fewer than the week', group('a', 4, T1, DAY), { a: { at: T1, calls: 10, windows: { [WEEK]: 10, [DAY]: 3 } } }, false],
  ['the older calls a week counts up to the moment a day was marked at', group('a', 10), { a: { at: T1, calls: 3, windows: { [DAY]: 3 } } }, true],
  ['the calls a day counts up to the moment a week was marked at', group('a', 3, T1, DAY), { a: { at: T1, calls: 10, windows: { [WEEK]: 10 } } }, true],
  ['a hand-made span up to the moment a day was marked at', group('a', 7, T1, null), { a: { at: T1, calls: 3, windows: { [DAY]: 3 } } }, true],
  ['a later call that a week counts after a day was marked', group('a', 11, T2), { a: { at: T1, calls: 3, windows: { [DAY]: 3 } } }, false],
  ['any count at the moment of a mark that names no period', group('a', 13), { a: { at: T1, calls: 12 } }, true],
  ['fewer calls up to the moment of the mark', group('a', 3), { a: { at: T1, calls: 12 } }, true],
  ['calls that all ended before the mark, however many', group('a', 40), { a: { at: T2, calls: 12 } }, true],
  ['the same moment written another way', group('a', 12, '2026-12-16T09:18:00+08:00'), { a: { at: T1, calls: 12 } }, true],
  ['no moment on either side and no more calls', group('a', 12, null), { a: { at: null, calls: 12 } }, true],
  ['no moment on either side and one more call', group('a', 13, null), { a: { at: null, calls: 12 } }, false],
  ['no moment in the answer', group('a', 13, null), { a: { at: T1, calls: 12 } }, false],
  ['no moment and more calls than the period of the mark had', group('a', 13, null), { a: { at: null, calls: 3, windows: { [DAY]: 3 } } }, false],
  ['no moment and no more calls than the period of the mark had', group('a', 3, null, DAY), { a: { at: null, calls: 12, windows: { [WEEK]: 12 } } }, true],
  ['a mark whose moment cannot be read', group('a', 12), { a: { at: 'yesterday', calls: 12 } }, true],
  ['calls with no key', group(null, 12), { __unknown__: { at: T1, calls: 12 } }, true],
  ['the mark of another key', group('b', 1), { a: { at: T2, calls: 12 } }, false],
  ['a key named like something every object has', group('constructor', 1), {}, false],
])('%s', (_, of, marks, seen) => {
  expect(isRefusedAcked(of, marks)).toBe(seen)
})

test('a mark is the time of the last call and the count, also by the period it was counted over; there is one for each key, and at once', () => {
  const seen = acks()
  const all = [group(null, 12), group('team-b', 1, T2, DAY), group('__proto__', 2, null), group('team-c', 5, T1, null)]
  act(() => ackRefused(all))
  expect(window.localStorage.getItem(KEY)).toBe(`{"__unknown__":{"at":"${T1}","calls":12,"windows":{"7d":12}},"team-b":{"at":"${T2}","calls":1,"windows":{"last:24h":1}},"__proto__":{"at":null,"calls":2,"windows":{"7d":2}},"team-c":{"at":"${T1}","calls":5,"windows":{}}}`)
  expect(all.map((g) => isRefusedAcked(g, seen.current))).toEqual([true, true, true, true])
})

test.each<[string, RefusedGroup, RefusedGroup]>([
  ['the last day', group('a', 3, T1, DAY), group('a', 10)],
  ['a week', group('a', 10), group('a', 3, T1, DAY)],
])('what was marked over %s stays marked over the other period, and a later call brings it back in both', (_, marked, other) => {
  const seen = acks()
  act(() => ackRefused([marked]))
  expect([marked, other, group('a', 5, T1, null)].map((g) => isRefusedAcked(g, seen.current))).toEqual([true, true, true])
  expect(isRefusedAcked({ ...marked, calls: marked.calls + 1 }, seen.current), 'one more at the same moment, in the period that was marked').toBe(false)
  expect([marked, other].map((g) => isRefusedAcked({ ...g, calls: 1, last_call_at: T2 }, seen.current))).toEqual([false, false])
  act(() => ackRefused([other]))
  expect(stored(), 'each period keeps its own count').toEqual({ a: { at: T1, calls: 10, windows: { [DAY]: 3, [WEEK]: 10 } } })
  expect([marked, other].map((g) => isRefusedAcked({ ...g, calls: g.calls + 1 }, seen.current))).toEqual([false, false])
})

test('no count is ever lowered at one moment, and a later call starts them anew', () => {
  act(() => ackRefused([group('a', 12)]))
  for (const fewer of [group('a', 3, T1, DAY), group('a', 2, T1, DAY), group('a', 5), group('a', 1, T1, null)]) act(() => ackRefused([fewer]))
  expect(stored()).toEqual({ a: { at: T1, calls: 12, windows: { [WEEK]: 12, [DAY]: 3 } } })
  act(() => ackRefused([group('a', 4, T2)]))
  expect(stored()).toEqual({ a: { at: T2, calls: 4, windows: { [WEEK]: 4 } } })
  act(() => ackRefused([group('a', 99)]))
  expect(stored(), 'an answer from before does not take it back').toEqual({ a: { at: T2, calls: 4, windows: { [WEEK]: 4 } } })
})

test('a mark with a moment and one without come to both: the moment stays, so a later call is never hidden by an old count', () => {
  const seen = acks()
  for (const [first, second] of [[group('a', 3), group('a', 12, null)], [group('b', 12, null), group('b', 3)]]) {
    act(() => ackRefused([first]))
    act(() => ackRefused([second]))
    expect([first, second].map((g) => isRefusedAcked(g, seen.current))).toEqual([true, true])
    expect(isRefusedAcked({ ...first, calls: 1, last_call_at: T2 }, seen.current)).toBe(false)
  }
})

test('a mark made in another tab is seen here, one made here keeps it, and a cleared storage has none', () => {
  const seen = acks()
  elsewhere(JSON.stringify({ a: { at: T1, calls: 1 } }))
  expect(isRefusedAcked(group('a', 1), seen.current)).toBe(true)
  elsewhere(JSON.stringify({ a: { at: T2, calls: 1 } }), 'godwit.theme')
  expect(seen.current, 'an event of another key is not read').toEqual({ a: { at: T1, calls: 1 } })
  act(() => ackRefused([group('b', 2)]))
  expect(stored()).toEqual({ a: { at: T2, calls: 1 }, b: { at: T1, calls: 2, windows: { [WEEK]: 2 } } })
  elsewhere(null, null)
  expect(seen.current).toEqual({})
})

test('two tabs that mark one key over two periods keep both counts, whether or not the second was told of the first', () => {
  const other = JSON.stringify({ a: { at: T1, calls: 3, windows: { [DAY]: 3 } } })
  for (const key of [KEY, 'godwit.theme']) {
    elsewhere(other, key)
    act(() => ackRefused([group('a', 10)]))
    expect(stored(), key).toEqual({ a: { at: T1, calls: 10, windows: { [DAY]: 3, [WEEK]: 10 } } })
    elsewhere(null, null)
  }
})

test('a browser that keeps nothing still remembers for the page: neither a read nor a write is an error', () => {
  const denied = () => {
    throw new DOMException('denied', 'SecurityError')
  }
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(denied)
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(denied)
  const seen = acks()
  act(() => ackRefused([group('a', 1)]))
  act(() => ackRefused([group(null, 12)]))
  expect([group('a', 1), group(null, 12)].map((g) => isRefusedAcked(g, seen.current))).toEqual([true, true])
  expect(isRefusedAcked(group('a', 1, T2), seen.current)).toBe(false)
})

test.each<[string, RefusedGroup]>([
  ['a later call', group('a', 1, T2)],
  ['one more call at the same moment', group('a', 13)],
  ['the same moment over the other period', group('a', 3, T1, DAY)],
])('a full storage takes no new mark and still gives the old one: a key marked again for %s stays marked when another key is', (_, again) => {
  const seen = acks()
  act(() => ackRefused([group('a', 12)]))
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
    throw new DOMException('full', 'QuotaExceededError')
  })
  act(() => ackRefused([again]))
  act(() => ackRefused([group('b', 1)]))
  expect(stored(), 'the storage has only the old mark').toEqual({ a: { at: T1, calls: 12, windows: { [WEEK]: 12 } } })
  expect([again, group('b', 1)].map((g) => isRefusedAcked(g, seen.current))).toEqual([true, true])
  expect(isRefusedAcked({ ...again, calls: again.calls + 1 }, seen.current), 'and the count of its period is still there').toBe(false)
})

test.each([
  ['not JSON', '{"a":', {}],
  ['null', 'null', {}],
  ['a list', '[1,"x"]', {}],
  ['a number', '7', {}],
  ['some marks and other things', JSON.stringify({ a: { at: T1, calls: 1 }, b: 3, c: null, d: { at: 5, calls: 1 }, e: { at: T1, calls: '1' }, f: { calls: 1 } }), { a: { at: T1, calls: 1 } }],
  ['a count past every number', `{"a":{"at":"${T1}","calls":1e999}}`, {}],
  ['a mark that names no period', JSON.stringify({ a: { at: T1, calls: 1 } }), { a: { at: T1, calls: 1 } }],
  ['counts by period that are none', JSON.stringify({ a: { at: T1, calls: 1, windows: { [WEEK]: 1 } }, b: { at: T1, calls: 1, windows: null }, c: { at: T1, calls: 1, windows: 1 }, d: { at: T1, calls: 1, windows: { [WEEK]: '1' } } }), { a: { at: T1, calls: 1, windows: { [WEEK]: 1 } } }],
])('what is kept and is no mark reads as none: %s', async (_, kept, marks) => {
  const seen = acks()
  elsewhere(kept)
  expect(seen.current).toEqual(marks)
  vi.resetModules()
  const fresh = await import('./refused-ack')
  expect(renderHook(() => fresh.useRefusedAcks()).result.current, 'and so when the page opens').toEqual(marks)
})

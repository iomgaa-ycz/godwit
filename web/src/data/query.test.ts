import { expect, test } from 'vitest'
import { callsQueryString, myCallsQueryString, myStatsQueryString, statsQueryString, type RawQuery } from './api'

const NOTHING: [string, string | number | boolean | null | undefined][] = [
  ['an empty string', ''],
  ['null', null],
  ['undefined', undefined],
  ['false', false],
]
const KEYS = ['project', 'model', 'call_id', 'declared_project', 'account', 'code', 'session'] as const

test.each(NOTHING)('a filter given as %s sends no key, on calls and on stats; the real values beside it are sent', (_, empty) => {
  const raw: RawQuery = { period: 'last:24h', ...Object.fromEntries(KEYS.map((k) => [k, empty])), failed: empty, queued: empty, cache_hit: empty }
  expect(callsQueryString({ ...raw, limit: 20 })).toBe('limit=20&period=last%3A24h')
  expect(statsQueryString({ ...raw, dimension: 'account' })).toBe('dimension=account&period=last%3A24h')
  const url = callsQueryString({ ...raw, project: 'p' })
  for (const key of KEYS.filter((k) => k !== 'project')) expect(new URLSearchParams(url).has(key)).toBe(false)
  expect(new URLSearchParams(url).get('project')).toBe('p')
})

test('the two pricing filters ask either way: false is sent, and left out they are not', () => {
  for (const ask of [callsQueryString, statsQueryString, myCallsQueryString, myStatsQueryString]) {
    expect(ask({ cost_missing: false, list_unpriced: false })).toBe('cost_missing=false&list_unpriced=false')
    expect(ask({ cost_missing: true, list_unpriced: undefined })).toBe('cost_missing=true')
  }
})

test('a member never asks by pricing status', () => {
  expect(callsQueryString({ pricing_status: 'unpriced' })).toBe('pricing_status=unpriced')
  for (const ask of [myCallsQueryString, myStatsQueryString]) expect(ask({ pricing_status: 'unpriced' } as RawQuery)).toBe('')
})

test('a true flag is sent as true, and a zero is a value, not an empty one', () => {
  expect(callsQueryString({ failed: true, offset: 0 })).toBe('failed=true&offset=0')
})

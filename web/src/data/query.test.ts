import { expect, test } from 'vitest'
import { callsQueryString, statsQueryString, type RawQuery } from './api'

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

test('a true flag is sent as true, and a zero is a value, not an empty one', () => {
  expect(callsQueryString({ failed: true, offset: 0 })).toBe('failed=true&offset=0')
})

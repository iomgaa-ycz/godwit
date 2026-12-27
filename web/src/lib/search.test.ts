import { expect, test } from 'vitest'
import { router } from '../app/router'
import { safeNext } from '../app/session'
import { parseSearchString as parse, stringifySearchRecord as stringify } from './search'

const LONG = '12345678901234567890123456789012'

test('only the numeric keys turn into numbers, and only for a plain positive integer of at most 15 digits', () => {
  for (const key of ['page', 'from', 'to', 'status', 'upstream_status']) {
    expect(parse(`${key}=2`)[key]).toBe(2)
    expect(parse(`${key}=999999999999999`)[key]).toBe(999999999999999)
    for (const bad of ['0', '02', '1e3', '1.0', '+5', '-1', '0x10', '１２', '1_0', '', ' 2', '1234567890123456', LONG, 'abc']) expect(parse(`${key}=${encodeURIComponent(bad)}`)[key], `${key}=${bad}`).toBe(bad)
  }
  expect(parse('from=1765958400000&to=1765962000000')).toEqual({ from: 1765958400000, to: 1765962000000 })
})

test('every other key stays the decoded text: an ID, a name or a flag word is never read as a number, a boolean or null', () => {
  expect(parse(`project=123&call_id=1e3&call_id=2&model=true&key=null&session=${LONG}&process=0.5`)).toEqual({ project: '123', call_id: '1e3', model: 'true', key: 'null', session: LONG, process: '0.5' })
  expect(parse(`call_id=${LONG}`).call_id).toBe(LONG)
  expect(parse('x=%7B%22a%22%3A1%7D&y=%5B1%2C2%5D&z=1.5e3')).toEqual({ x: '{"a":1}', y: '[1,2]', z: '1.5e3' })
})

test('the boolean keys read only the words true and false', () => {
  const keys = ['failed', 'stream', 'cache_hit', 'direct_key', 'queued', 'waited', 'switched', 'code_missing', 'group']
  for (const key of keys) {
    expect([parse(`${key}=true`)[key], parse(`${key}=false`)[key]]).toEqual([true, false])
    for (const other of ['1', 'yes', 'TRUE', 'True', '']) expect(parse(`${key}=${other}`)[key]).toBe(other)
  }
  expect(parse('project=true&project=false').project).toBe('true')
})

test('a repeated key keeps its first value, whatever it is, and an empty or missing value is an empty string', () => {
  expect(parse('page=abc&page=2')).toEqual({ page: 'abc' })
  expect(parse('page=2&page=abc')).toEqual({ page: 2 })
  expect(parse('process=&process=2026-12-17T01:02:03.123456789Z')).toEqual({ process: '' })
  expect(parse('?a&b=&=c&&d=1')).toEqual({ a: '', b: '', d: '1' })
})

test('decoding and writing: escapes and plus decode, a bad escape stays as written; strings are encoded once, numbers and booleans plain, empty values left out', () => {
  expect(parse('name=a%2Fb+c%20d&%E4%B8%AD=%E6%96%87&bad=100%')).toEqual({ name: 'a/b c d', 中: '文', bad: '100%' })
  expect(parse('process=2026-12-17T01%3A02%3A03.123456789Z').process).toBe('2026-12-17T01:02:03.123456789Z')
  expect(stringify({ project: 'a b/ü', page: 2, failed: true, model: undefined, key: null })).toBe('?project=a%20b%2F%C3%BC&page=2&failed=true')
  expect(stringify({})).toBe('')
  const round = { project: '123', call_id: LONG, page: 3, queued: true }
  expect(parse(stringify(round))).toEqual(round)
})

test('the router reads and writes its URL with these two functions, and the sign-in landing keeps the same readings', () => {
  expect(router.options.parseSearch('?project=123&call_id=1e3&page=2')).toEqual({ project: '123', call_id: '1e3', page: 2 })
  expect(router.options.stringifySearch?.({ project: '123', page: 2 })).toBe('?project=123&page=2')
  const landing = safeNext(`/accounts?bucket=attention&page=2&call_id=${LONG}&project=true`, router)
  expect(landing).toMatchObject({ to: '/accounts', search: { bucket: 'attention', page: 2, call_id: LONG, project: 'true' } })
})

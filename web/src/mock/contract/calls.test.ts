import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from 'vitest'
import { TOKEN_MEASURES } from '../../lib/usage'
import { addUsage, callAnswer, callsAnswer, chatUsage, statsAnswer } from './calls'

test('the finished list and the running list partition the ledger', () => {
  const finished = callsAnswer({ period: '7d', limit: 100 })
  const running = callsAnswer({ segment: 'running', limit: 100 })
  expect(running.rows.every((r) => r.ended_at === null)).toBe(true)
  expect(finished.rows.every((r) => r.ended_at !== null)).toBe(true)
  expect(finished.total + running.total).toBe(83)
})

test('the statistics add up to the rows they were asked about', () => {
  const stats = statsAnswer({ period: '7d' })
  expect(stats.total.calls).toBe(callsAnswer({ period: '7d', limit: 100 }).total)
  expect(Object.values(stats.total.segments).reduce((a, b) => a + b, 0)).toBe(stats.total.calls)
  expect(stats.buckets.reduce((n, b) => n + b.calls, 0)).toBe(stats.total.calls)
})

test('a grouped answer has one group per key and the groups add up to the total', () => {
  const stats = statsAnswer({ period: '7d', dimension: 'project' })
  expect((stats.groups ?? []).reduce((n, g) => n + g.calls, 0)).toBe(stats.total.calls)
  expect(new Set((stats.groups ?? []).map((g) => g.key)).size).toBe(stats.groups?.length)
})

test('a call is found by its id with or without its process start, and an unknown one is not found', () => {
  const one = callAnswer('100003')
  expect(callAnswer(`100003@${one.process_start}`).id).toBe('100003')
  expect(() => callAnswer('100003@2020-01-01T00:00:00.000000000Z')).toThrow()
  expect(() => callAnswer('999999')).toThrow()
})

test('the same question gets the same answer', () => {
  expect(callsAnswer({ period: '7d', limit: 10 })).toEqual(callsAnswer({ period: '7d', limit: 10 }))
})

const GATEWAY_CODES: Record<string, string> = {
  retry_exhausted: 'internal/kernel/engine/records.go',
  project_not_allowed: 'plugins/auth/statickeys/statickeys.go',
}

test('every reason code the development ledger writes is one the gateway gives, and the Go code still spells it', () => {
  const written = new Set(callsAnswer({ period: '7d', limit: 1000 }).rows.flatMap((r) => (r.code === null ? [] : [r.code])))
  expect(written.size).toBeGreaterThan(0)
  for (const code of written) {
    expect(Object.keys(GATEWAY_CODES), code).toContain(code)
    expect(readFileSync(join(process.cwd(), '..', GATEWAY_CODES[code] as string), 'utf8'), code).toContain(`"${code}"`)
  }
})

const FOUR = Object.values(TOKEN_MEASURES).sort()

test('the usage of a call has the four measures the gateway writes, in its unit, and one more in the calls made to have it', () => {
  const usages = [...callsAnswer({ period: '7d', limit: 1000 }).rows.map((r) => r.usage), callAnswer('100000').attempt_records?.at(-1)?.usage ?? {}].filter((u) => Object.keys(u).length > 0)
  expect(usages.length).toBeGreaterThan(0)
  for (const u of usages) {
    expect(Object.keys(u).filter((k) => k !== 'audio_seconds').sort()).toEqual(FOUR)
    for (const k of FOUR) expect(u[k]).toMatchObject({ unit: 'token' })
  }
})

test('the calls take every shape of usage: measured, a measured zero, estimated, partly reported, not reported, none', () => {
  const shapes = Array.from({ length: 8 }, (_, i) => chatUsage(i))
  const sources = shapes.map((u) => FOUR.map((k) => u[k]?.source ?? 'none'))
  expect(shapes[1]?.output_tokens).toEqual({ value: 0, unit: 'token', source: 'measured' })
  for (const one of ['measured', 'estimated', 'unavailable', 'none']) expect(sources.flat(), one).toContain(one)
  expect(sources.some((s) => s.every((x) => x === 'unavailable'))).toBe(true)
})

test('usage adds up the way the ledger adds it', () => {
  const u = (value: number, source: 'measured' | 'estimated' | 'unavailable', unit = 'token') => ({ x: { value, unit, source } })
  expect(addUsage([u(2, 'measured'), u(3, 'estimated'), u(0, 'unavailable')])).toEqual(u(5, 'estimated'))
  expect(addUsage([u(0, 'unavailable'), u(4, 'measured')])).toEqual(u(4, 'measured'))
  expect(addUsage([u(0, 'unavailable'), u(0, 'unavailable')])).toEqual(u(0, 'unavailable'))
  expect(addUsage([u(1, 'measured'), u(1, 'measured', 'second')])).toEqual({ x: { value: 2, unit: null, source: 'measured' } })
  expect(addUsage([])).toEqual({})
})

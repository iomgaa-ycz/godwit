import { expect, test } from 'vitest'
import type { CallRow, StatsMetrics } from '../../data/contract'
import { PRICED_CALLS } from './pricing'
import { createWorld } from './world'

const WEEK = { period: '7d', limit: 100 } as const
const sum = (rows: CallRow[], key: 'cost_micros' | 'list_cost_micros' | 'failed_cost_micros' | 'blocked_cost_micros') => rows.reduce((n, r) => n + (r[key] ?? 0), 0)

test('pricing off: every amount and count is null, the price table is unavailable, and so is every question about cost', async () => {
  const world = createWorld()
  const { rows, currency } = await world.calls(WEEK)
  expect(currency).toBeNull()
  expect(rows.every((r) => r.cost_micros === null && r.pricing_status === null && r.list_unpriced === null)).toBe(true)
  expect((await world.callsStats({ period: '7d' })).total).toMatchObject({ cost_micros: null, unpriced_calls: null, cost_missing_calls: null })
  const off = { code: 'pricing_unavailable', status: 503 }
  await expect(world.pricing()).rejects.toEqual(off)
  await expect(world.calls({ pricing_status: 'priced' })).rejects.toEqual(off)
  await expect(world.calls({ sort_by: 'cost' })).rejects.toEqual(off)
  await expect(world.callsStats({ cost_missing: false })).rejects.toEqual(off)
  await expect(world.myCalls({ list_unpriced: false })).rejects.toEqual(off)
  expect((await world.capabilities()).features.pricing).toBe(false)
})

test('pricing on: the calls take every status, the counts match the filters and the sums match the rows', async () => {
  const world = createWorld({ pricing: 'on' })
  const { rows } = await world.calls(WEEK)
  const { total } = await world.callsStats({ period: '7d' })
  expect(new Set(rows.map((r) => r.pricing_status))).toEqual(new Set(['priced', 'unpriced', 'exempt', 'no_usage', null]))
  for (const key of ['cost_micros', 'list_cost_micros', 'failed_cost_micros', 'blocked_cost_micros'] as const) expect(total[key], key).toBe(sum(rows, key))
  const counted: [keyof StatsMetrics, object][] = [['unpriced_calls', { pricing_status: 'unpriced' }], ['list_unpriced_calls', { list_unpriced: true }], ['cost_missing_calls', { cost_missing: true }]]
  for (const [count, filter] of counted) {
    expect(total[count], count).toBeGreaterThan(0)
    expect((await world.calls({ ...WEEK, ...filter })).total, count).toBe(total[count])
    expect((await world.calls({ segment: 'running', ...filter })).total, count).toBe(0)
  }
  const withRecord = (await world.calls({ ...WEEK, cost_missing: false })).total
  expect(withRecord + (total.cost_missing_calls ?? 0)).toBe(rows.length)
  await expect(world.calls({ segment: 'running', sort_by: 'cost' })).rejects.toMatchObject({ code: 'bad_request' })
  const byCost = (await world.calls({ ...WEEK, sort_by: 'cost', order: 'asc' })).rows.map((r) => r.cost_micros)
  expect(byCost).toEqual([...byCost].sort((a, b) => Number(a === null) - Number(b === null) || (a ?? 0) - (b ?? 0)))
})

test('the attempts of a call add up to its amounts, and an attempt without a price has none', async () => {
  const world = createWorld({ pricing: 'on' })
  const partly = await world.call(PRICED_CALLS.partlyUnpriced)
  const attempts = partly.attempt_records ?? []
  expect(attempts.map((a) => a.cost_micros)).toContain(null)
  expect(attempts.reduce((n, a) => n + (a.cost_micros ?? 0), 0)).toBe(partly.cost_micros)
  expect(partly).toMatchObject({ pricing_status: 'unpriced', list_unpriced: true })
  expect(await world.call(PRICED_CALLS.failureUnpriced)).toMatchObject({ pricing_status: 'unpriced', failed_cost_micros: null, blocked_cost_micros: null })
  expect(await world.call(PRICED_CALLS.listUnpriced)).toMatchObject({ pricing_status: 'priced', list_unpriced: true, list_cost_micros: null })
  expect(await world.call(PRICED_CALLS.cacheHit)).toMatchObject({ cache_hit: true, pricing_status: 'exempt', cost_micros: null, price_version: null })
})

test('only the unpriced mode serves models without a price', async () => {
  const bare = async (pricing: 'on' | 'unpriced') => (await createWorld({ pricing }).pricing()).models.filter((m) => m.accounts.some((a) => a.price === null)).map((m) => m.upstream_model)
  expect(await bare('on')).toEqual([])
  expect(await bare('unpriced')).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
})

test.each([
  ['live', { display_rate_source: 'live', display_rate_at: '2026-12-16T00:00:00.000Z', display_rate_stale: false }],
  ['builtin', { display_rate_source: 'builtin', display_rate_at: '2026-11-07T00:00:00.000Z', display_rate_stale: true }],
  ['config', { display_rate_source: 'config', display_rate_at: null }],
  ['none', { currency: 'USD', display_currency: null, display_rate: null }],
] as const)('a %s rate is given alike by the lists, the statistics, the details, the projects and the table', async (rate, fields) => {
  const world = createWorld({ pricing: 'on', rate })
  for (const answer of [await world.calls({}), await world.callsStats({}), await world.callsStats({ dimension: 'account' }), await world.call('100003'), await world.myCall('100003'), (await world.myProject('beta')).own_summary, await world.pricing()]) expect(answer).toMatchObject(fields)
})

test('a member is told list amounts and nothing of what the calls really cost', async () => {
  const world = createWorld({ pricing: 'on' })
  const told = JSON.stringify([await world.myCalls({ limit: 100 }), await world.myCallsStats({ dimension: 'project' }), await world.myCall('100003'), await world.myProjects()])
  expect(told).toContain('"list_cost_micros":')
  for (const key of ['cost_micros', 'failed_cost_micros', 'blocked_cost_micros', 'unpriced_calls', 'pricing_status', 'price_source', 'price_version']) expect(told, key).not.toContain(`"${key}"`)
})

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

test('a price set on the page is in force at once, goes before the configuration for the same target only, and leaves with its setting', async () => {
  const world = createWorld({ pricing: 'on' })
  const own = { currency: 'USD', input: 7, output: 7, cache_read: 7, cache_write: 7 }
  const table = async () => {
    const answer = await world.pricing()
    const model = answer.models.find((m) => m.upstream_model === 'glm-5.3')!
    const on = (id: string) => model.accounts.find((a) => a.account === id)!
    return { answer, model, main: on('glm-main'), spare: on('glm-spare') }
  }
  const before = await table()
  const { revision, price_version } = await world.setPriceOverride({ upstream_model: 'GLM-5.3', expected_revision: null, price: own })
  const set = await table()
  expect(set.answer).toMatchObject({ price_version, overrides: [{ account: null, upstream_model: 'GLM-5.3', revision, problem: null }] })
  expect(set.model).toMatchObject({ list_price: { input: 7 }, list_price_source: 'model_default', list_price_origin: 'store' })
  expect(set.spare).toEqual(before.spare)
  await world.setPriceOverride({ account: 'glm-spare', upstream_model: 'glm-5.3', expected_revision: null, price: { ...own, input: 9 } })
  expect((await table()).spare).toMatchObject({ price: { input: 9 }, price_source: 'account_model', price_origin: 'store' })
  await world.setPriceOverride({ account: 'glm-main', expected_revision: null, price_rate: '0.50' })
  expect((await table()).answer.account_rates).toEqual([{ account: 'glm-main', price_rate: '0.5', origin: 'store' }])
  await world.deletePriceOverride({ upstream_model: 'glm-5.3', expected_revision: revision! })
  expect((await table()).model.list_price).toEqual(before.model.list_price)
  expect((await table()).main.price).not.toEqual(before.main.price)
})

test('a price is refused for the first thing that is wrong with it', async () => {
  const world = createWorld({ pricing: 'on' })
  const price = { currency: 'USD', input: 1, output: 1, cache_read: 1, cache_write: 1 }
  const set = (over: object) => world.setPriceOverride({ upstream_model: 'm', expected_revision: null, price, ...over }).catch((e: { code: string }) => e.code)
  expect([
    await set({ upstream_model: '*' }),
    await set({ price: undefined, price_rate: '0.5' }),
    await set({ account: 'nope', price: { ...price, currency: 'JPY' } }),
    await set({ price: { ...price, currency: 'JPY' }, expected_revision: 9 }),
    await set({ expected_revision: 9 }),
  ]).toEqual(['bad_request', 'bad_request', 'account_not_found', 'price_not_convertible', 'revision_conflict'])
  for (let i = 0; i < 1_000; i++) await set({ upstream_model: `m${i}` })
  expect(await set({})).toBe('too_many_overrides')
  expect(await set({ upstream_model: 'm0', expected_revision: 1 })).toMatchObject({ revision: 1_001 })
})

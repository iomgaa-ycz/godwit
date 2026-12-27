import { expect, test } from 'vitest'
import type { EventImpactFilter } from '../../data/contract'
import { toCallsQuery } from '../../data/contract'
import { EVENT_IDS } from './events'
import { createWorld } from './world'

const world = createWorld()
const going = ['probe', 'breaker', 'rate', 'quota', 'lock'] as const
const idsOf = async (q: Parameters<typeof world.events>[0]): Promise<string[]> => (await world.events(q)).events.map((e) => e.id)
const named = (...tags: (keyof typeof EVENT_IDS)[]): string[] => tags.map((t) => EVENT_IDS[t])

test('the window decides how many events there are, and exactly five go on', async () => {
  expect((await world.events({ period: '7d' })).total).toBe(8)
  expect((await world.events({ period: 'last:24h' })).total).toBe(7)
  expect(await idsOf({ ongoing: true })).toHaveLength(5)
  expect(await idsOf({ ongoing: false, period: '7d' })).toHaveLength(3)
})

test('sorting by end puts the going events in the order of their IDs, descending or the reverse', async () => {
  expect((await idsOf({ sort_by: 'end', order: 'desc', limit: 5 }))).toEqual(named(...going))
  expect(await idsOf({ ongoing: true, sort_by: 'end', order: 'asc' })).toEqual(named(...going).reverse())
})

test('each filter of the list takes what it names and the page cuts the answer', async () => {
  expect(await idsOf({ account: 'deepseek-b' })).toEqual(named('relay'))
  expect(await idsOf({ account: 'codex-a' })).toEqual(named('lock'))
  expect(await idsOf({ project: 'alpha', sort_by: 'start', order: 'asc' })).toEqual(named('slow', 'relay', 'rate'))
  expect(new Set(await idsOf({ kind: 'upstream_down' }))).toEqual(new Set(named('breaker', 'probe', 'relay', 'old')))
  expect((await world.events({ limit: 2, offset: 1 })).events).toHaveLength(2)
  const page = await world.events({ limit: 2 })
  expect([page.limit, page.offset, page.total]).toEqual([2, 0, 8])
  expect(await idsOf({ model: 'DEEPSEEK-V4-PRO' })).toHaveLength(2)
})

test('an event that is going on has the window\'s end for its end, and the others have their own', async () => {
  const events = (await world.events({ period: '7d' })).events
  for (const id of named(...going)) expect(events.find((e) => e.id === id)?.ended_at).toBeNull()
  for (const id of named('relay', 'slow', 'old')) expect(events.find((e) => e.id === id)?.ended_at).not.toBeNull()
  const [brk, probe] = [events.find((e) => e.id === EVENT_IDS.breaker), events.find((e) => e.id === EVENT_IDS.probe)]
  expect([brk?.recovers_at, probe?.recovers_at]).toEqual([null, null])
})

test('the relayed event has its jobs, policies and counts, and the others the counts the design gives', async () => {
  const relay = await world.event(EVENT_IDS.relay)
  expect(relay.event.projects).toEqual(['alpha', 'beta'])
  expect(relay.event.policies).toEqual(['online', 'standard'])
  expect(relay.partial).toBe(true)
  expect(relay.totals).toMatchObject({ absorbed: 1, waited: 1, unsaved: 1, affected_calls: 3 })
  for (const tag of ['rate', 'quota', 'slow'] as const) expect((await world.event(EVENT_IDS[tag])).totals).toMatchObject({ waited: 1, affected_calls: 1 })
  for (const tag of ['lock', 'breaker', 'probe', 'old'] as const) expect((await world.event(EVENT_IDS[tag])).totals.affected_calls).toBe(0)
})

test('the slow-first-byte event starts at the attempt whose first byte took longer than the threshold', async () => {
  const slow = await world.event(EVENT_IDS.slow)
  expect(slow.event.account_spans).toEqual([])
  const call = await world.call('100012')
  const first = (call.attempt_records ?? []).map((a) => a.first_event_ms ?? 0)
  const threshold = Number.parseInt(slow.events_config.slow_first_token.threshold, 10) * 1000
  expect(Math.max(...first)).toBeGreaterThanOrEqual(threshold)
})

test('the whole ledger is a window of its own, from the earliest sample', async () => {
  const all = await world.calls({ period: 'all', limit: 500 })
  expect(all.window.period).toBe('all')
  const earliest = Math.min(...all.rows.map((r) => Date.parse(r.started_at)))
  expect(Date.parse(all.window.from)).toBeLessThanOrEqual(earliest)
})

test('what an event says it touched is what its calls lists hold, and so is every group of its impact table', async () => {
  for (const tag of Object.keys(EVENT_IDS).filter((k) => k !== 'gone') as (keyof typeof EVENT_IDS)[]) {
    const id = EVENT_IDS[tag]
    const detail = await world.event(id)
    const ended = await world.calls({ event: id, period: 'all', limit: 500 })
    const running = await world.calls({ event: id, segment: 'running', limit: 500 })
    expect(ended.total + running.total, tag).toBe(detail.event.affected_calls)
    for (const g of detail.impacts) {
      const q = toCallsQuery(impactAddressToQuery(g.filter))
      expect((await world.calls({ ...q, limit: 500 })).total, `${tag} ${g.impact}`).toBe(g.calls)
    }
  }
})

function impactAddressToQuery(filter: EventImpactFilter): Record<string, string | number | boolean> {
  const { code_missing, period, segment, ...rest } = filter
  return { ...rest, ...(code_missing ? { code_missing: true } : {}), ...(period ? { period } : {}), ...(segment ? { segment } : {}) }
}

test('a row says which events it belongs to only when the query asks about events', async () => {
  const plain = await world.calls({ period: 'all', limit: 500 })
  expect(plain.rows.every((r) => r.events === null)).toBe(true)
  const one = await world.calls({ event: EVENT_IDS.relay, period: 'all', limit: 500 })
  expect(one.rows.length).toBeGreaterThan(0)
  expect(one.rows.every((r) => (r.events ?? []).some((e) => e.id === EVENT_IDS.relay))).toBe(true)
  const none = await world.calls({ event: 'none', period: 'all', limit: 500 })
  expect(none.rows.every((r) => (r.events ?? []).length === 0)).toBe(true)
  expect(none.total + (await world.calls({ period: 'all', limit: 500 })).rows.filter((r) => (one.rows.some((o) => o.id === r.id))).length).toBeLessThanOrEqual(plain.total)
})

test('an unknown event is not found, a bad ID is a bad request, and a calls query with both none and an impact is refused', async () => {
  await expect(world.event(EVENT_IDS.gone)).rejects.toEqual({ code: 'event_not_found', status: 404 })
  await expect(world.event('nope')).rejects.toEqual({ code: 'bad_request', status: 400 })
  await expect(world.calls({ event: 'none', event_impact: 'absorbed' })).rejects.toEqual({ code: 'bad_request', status: 400 })
  await expect(world.callsStats({ event: 'none', event_impact: 'absorbed' })).rejects.toEqual({ code: 'bad_request', status: 400 })
})

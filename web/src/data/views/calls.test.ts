import { expect, test } from 'vitest'
import { canonicalCalls, OUTCOMES, planCalls, projectNames, readCalls, REST_OUTCOMES, restOf, restPatch, sameAddress, tileOf, tilePatch, TILES, topGroups, type Address, type Tile } from './calls'

const NOW = Date.UTC(2026, 11, 17, 12, 0, 0)
const plan = (a: Address) => planCalls(a, NOW)

test('the finished list asks for the default seven days and carries the filters it was given', () => {
  const p = plan({ project: 'alpha', model: 'glm-5.3' })
  expect(p.list).toEqual({ project: 'alpha', model: 'glm-5.3', period: '7d', limit: 100 })
  expect(p.blocked).toBeNull()
})

test('the old words read as the contract words in every request class', () => {
  const p = plan({ result: 'unsaved', mode: 'fast', key: 'team-a', declared: 'ghost', range: '24h' })
  expect(p.list).toMatchObject({ segment: 'not_recovered', policy: 'fast', key_id: 'team-a', declared_project: 'ghost', period: 'last:24h' })
  expect(p.chart).toMatchObject({ segment: 'not_recovered', policy: 'fast' })
  expect(p.tiles).not.toHaveProperty('segment')
  expect(p.groups).toMatchObject({ segment: 'not_recovered', dimension: 'code' })
})

test('the title counts never carry the result or the outcome, and the chart follows every filter', () => {
  const p = plan({ result: 'recovered', outcome: 'success', project: 'alpha' })
  expect(p.tiles).toEqual({ project: 'alpha', period: '7d' })
  expect(p.chart).toEqual({ project: 'alpha', outcome: 'success', period: '7d', segment: 'recovered' })
  expect(p.list).toMatchObject({ segment: 'recovered', outcome: 'success' })
})

test('the reason groups drop the outcome, code and status filters and are skipped for refused calls', () => {
  const p = plan({ result: 'not_recovered', outcome: 'exhausted', code: 'x', status: 504, project: 'alpha' })
  expect(p.groups).toEqual({ project: 'alpha', period: '7d', segment: 'not_recovered', dimension: 'code' })
  expect(plan({ outcome: 'refused' }).groups).toBeNull()
})

test('running calls take no window and no end-only filter, and keep the count separate', () => {
  const p = plan({ result: 'running', project: 'alpha', code: 'x', outcome: 'exhausted', period: '24h' })
  expect(p.running).toBe(true)
  expect(p.list).toEqual({ segment: 'running', project: 'alpha', limit: 100, code: 'x', outcome: 'exhausted' })
  expect(p.runningCount).toEqual({ segment: 'running', limit: 1, project: 'alpha' })
  expect(p.list).not.toHaveProperty('period')
  expect(p.chart).toBeNull()
})

test('a running list takes no window, whether the window comes from a period or from a hand-made span', () => {
  const byPeriod = plan({ result: 'running', period: '24h' }).list
  const bySpan = plan({ result: 'running', from: NOW - 3_600_000, to: NOW }).list
  for (const list of [byPeriod, bySpan]) {
    expect(list).not.toHaveProperty('period')
    expect(list).not.toHaveProperty('start_time')
    expect(list).not.toHaveProperty('end_time')
  }
})

test('a running list sorts by the five sorts it knows and falls back to the start for the others', () => {
  for (const by of ['duration', 'attempts', 'project', 'model']) expect(plan({ result: 'running', sort_by: by }).list).toMatchObject({ sort_by: by })
  for (const by of ['end', 'status', 'tokens', 'nope']) expect(plan({ result: 'running', sort_by: by }).list).not.toHaveProperty('sort_by')
  expect(plan({ result: 'running', sort: 'duration' }).list).toMatchObject({ sort_by: 'duration' })
  expect(plan({ sort_by: 'end', order: 'asc' }).list).toMatchObject({ sort_by: 'end', order: 'asc' })
})

test('a hand-made window is sent as two instants and is never replaced by the default window', () => {
  const from = NOW - 7_200_000
  const to = NOW - 3_600_000
  const p = plan({ from, to, period: '24h' })
  expect(p.list).toMatchObject({ start_time: new Date(from).toISOString(), end_time: new Date(to).toISOString() })
  expect(p.list).not.toHaveProperty('period')
  expect(p.chart).toMatchObject({ start_time: new Date(from).toISOString() })
})

test('a refused address blocks every request and stays as it was written', () => {
  const cases: Address[] = [{ call_id: '1e3' }, { call_id: '1.0' }, { call_id: '0x10' }, { call_id: '+5' }, { status: 'abc' }, { outcome: 'nope' }, { phase: 'later' }, { from: NOW, to: NOW - 1000 }, { from: NOW, to: 'x' }]
  for (const a of cases) {
    const p = plan(a)
    expect(p.blocked, JSON.stringify(a)).not.toBeNull()
    expect([p.list, p.tiles, p.chart, p.groups]).toEqual([null, null, null, null])
  }
  expect(plan({ call_id: '0123' }).list).toMatchObject({ call_id: '0123' })
  expect(plan({ call_id: '12345678901234567890123456789012' }).list).toMatchObject({ call_id: '12345678901234567890123456789012' })
})

test('the canonical address keeps a refused key and its value as they were written', () => {
  const kept = canonicalCalls({ call_id: '1e3', mode: 'x', result: 'unsaved' }, NOW)
  expect(kept).toEqual({ call_id: '1e3', policy: 'x', result: 'not_recovered' })
  expect(canonicalCalls({ status: 'abc' }, NOW)).toEqual({ status: 'abc' })
  expect(canonicalCalls({ outcome: 'nope', end: 'exhausted' }, NOW)).toMatchObject({ outcome: 'nope' })
})

test('the canonical address is the contract words with the defaults left out, and applying it again changes nothing', () => {
  const messy: Address = { result: 'absorbed', end: 'stalled', key: 'k', noProject: 1, range: '24h', sort: 'duration', page: 3, state: 'in_flight', event: 'x' }
  const once = canonicalCalls(messy, NOW)
  expect(once).toEqual({ outcome: 'stalled', key_id: 'k', project: 'none', result: 'recovered', period: '24h', sort_by: 'duration', page: 3, event: 'x' })
  expect(sameAddress(canonicalCalls(once, NOW), once)).toBe(true)
  expect(canonicalCalls({ period: '7d', page: 1, sort_by: 'start' }, NOW)).toEqual({})
})

test('a contract word wins over its old name when both are present', () => {
  expect(plan({ key: 'old', key_id: 'new' }).list).toMatchObject({ key_id: 'new' })
  expect(plan({ key_id: 'new', key: 'old' }).list).toMatchObject({ key_id: 'new' })
  expect(plan({ mode: 'old', policy: 'new' }).list).toMatchObject({ policy: 'new' })
  expect(plan({ end: 'stalled', outcome: 'canceled' }).list).toMatchObject({ outcome: 'canceled' })
  expect(plan({ end: 'no_sources' }).list).toMatchObject({ reason: 'no_sources' })
  expect(plan({ result: 'recovered', state: 'in_flight' }).running).toBe(false)
})

test('the page number is a number from the second page on and becomes an offset', () => {
  expect(plan({ page: 3 }).list).toMatchObject({ offset: 200 })
  expect(plan({ page: 1 }).list).not.toHaveProperty('offset')
  expect(readCalls({ page: '2' }, NOW).page).toBe(1)
})

test('a project filter is a string whatever it looks like', () => {
  for (const name of ['123', 'true', 'null']) expect(plan({ project: name }).list).toMatchObject({ project: name })
})

test('every title tile lights exactly itself, and a click resets the whole slot', () => {
  const stale: Address = { result: 'recovered', outcome: 'refused', end: 'stalled', page: 4, phase: 'queued', project: 'alpha' }
  for (const tile of TILES) {
    const next = { ...stale, ...tilePatch(tile) }
    const clean = Object.fromEntries(Object.entries(next).filter(([, v]) => v !== undefined))
    expect(tileOf(clean, NOW), tile).toBe(tile)
    expect(clean.project).toBe('alpha')
    expect(clean.page).toBeUndefined()
  }
})

test('the refused tile asks for the refused outcome and never for the other segment', () => {
  expect(tilePatch('refused')).toMatchObject({ outcome: 'refused', result: undefined })
  expect(plan({ outcome: 'refused' }).list).toMatchObject({ outcome: 'refused' })
  expect(plan({ outcome: 'refused' }).list).not.toHaveProperty('segment')
  expect(plan({ outcome: 'refused' }).tiles).not.toHaveProperty('outcome')
})

test('clicking success after refused leaves no outcome behind', () => {
  const after = { outcome: 'refused', project: 'alpha', ...tilePatch('first_try') }
  expect(after.outcome).toBeUndefined()
  expect(planCalls(Object.fromEntries(Object.entries(after).filter(([, v]) => v !== undefined)), NOW).list).not.toHaveProperty('outcome')
})

test('the running tile drops the end-only filters', () => {
  const patch = tilePatch('running')
  for (const key of ['reason', 'code', 'code_missing', 'stop', 'status', 'outcome', 'end']) expect(key in patch && patch[key] === undefined, key).toBe(true)
  expect(patch.result).toBe('running')
})

test('an outcome of the menu lights its own line and no tile, and choosing it resets the slot, the code of another outcome and the reason view', () => {
  const stale: Address = { result: 'not_recovered', outcome: 'refused', end: 'stalled', code: 'project_required', code_missing: 1, group: 1, page: 4, phase: 'queued', project: 'alpha', period: '24h', model: 'glm-5.3' }
  for (const outcome of REST_OUTCOMES) {
    const clean = Object.fromEntries(Object.entries({ ...stale, ...restPatch(outcome) }).filter(([, v]) => v !== undefined))
    expect(clean).toEqual({ outcome, project: 'alpha', period: '24h', model: 'glm-5.3' })
    expect([restOf(clean, NOW), tileOf(clean, NOW)]).toEqual([outcome, null])
    const next = Object.fromEntries(Object.entries({ ...clean, ...tilePatch('all') }).filter(([, v]) => v !== undefined))
    expect([restOf(next, NOW), tileOf(next, NOW)]).toEqual([null, 'all'])
  }
  for (const address of [{}, { outcome: 'refused' }, { outcome: 'exhausted' }, { result: 'first_try', outcome: 'canceled' }, { result: 'other' }]) expect(restOf(address, NOW), JSON.stringify(address)).toBeNull()
})

test('every way a call can end has a tile or a line in the menu of the others', () => {
  const tiles = ['success', 'refused', 'exhausted', 'stalled', 'deadline_exceeded']
  expect([...tiles, ...REST_OUTCOMES].sort()).toEqual([...OUTCOMES].sort())
})

test('an address with a result and an outcome together lights no tile', () => {
  expect(tileOf({ result: 'recovered', outcome: 'success' }, NOW)).toBeNull()
  expect(tileOf({ result: 'other' }, NOW)).toBeNull()
  expect(tileOf({}, NOW)).toBe('all' satisfies Tile)
})

test('the first five reason groups stand, most calls first, and the rest fold', () => {
  const groups = ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((key, i) => ({ key, calls: i === 6 ? 9 : 1 }))
  const { top, rest } = topGroups(groups)
  expect(top.map((g) => g.key)).toEqual(['g', 'a', 'b', 'c', 'd'])
  expect(rest.map((g) => g.key)).toEqual(['e', 'f'])
})

test('a result word that only exists on every object is not a result', () => {
  for (const word of ['constructor', '__proto__', 'toString', 'hasOwnProperty']) {
    const p = plan({ result: word })
    expect(p.list, word).not.toHaveProperty('segment')
    expect(readCalls({ result: word }, NOW).result, word).toBeUndefined()
  }
})

test('an enormous page number keeps the row offset an exact integer', () => {
  const offset = (plan({ page: 999_999_999_999_999 }).list as { offset: number }).offset
  expect(Number.isSafeInteger(offset)).toBe(true)
})

test('a span outside the years 1970 to 9999 or with fractions is refused before any request', () => {
  for (const [from, to] of [[1000, 1e16], [-5, 100], [1.5, 100_000], [1000, 253_402_300_800_000]] as const) {
    const p = plan({ from, to })
    expect(p.blocked, `${from}..${to}`).not.toBeNull()
    expect(p.list).toBeNull()
  }
})

const EVENT = 'ev-rate_limited-1797400000000-00000000000000000000000000000001'

test('an event, an impact and the whole ledger pass through to every request, and the address keeps them', () => {
  const p = plan({ event: EVENT, event_impact: 'absorbed', period: 'all' })
  expect(p.blocked).toBeNull()
  expect(p.list).toMatchObject({ event: EVENT, event_impact: 'absorbed', period: 'all' })
  expect(p.tiles).toMatchObject({ event: EVENT, event_impact: 'absorbed', period: 'all' })
  expect(p.chart).toMatchObject({ event: EVENT, period: 'all' })
  expect(p.groups).toMatchObject({ event: EVENT, event_impact: 'absorbed', period: 'all' })
  expect(canonicalCalls({ event: EVENT, event_impact: 'absorbed', period: 'all', ev: EVENT }, NOW)).toEqual({ event: EVENT, event_impact: 'absorbed', period: 'all', ev: EVENT })
  expect(plan({ event: 'none' }).list).toMatchObject({ event: 'none' })
  expect(plan({ event_impact: 'moved' }).list).toMatchObject({ event_impact: 'moved' })
})

test('an empty event or impact is no filter, and the whole ledger alone survives the rewrite', () => {
  const p = plan({ event: '', event_impact: '' })
  expect(p.blocked).toBeNull()
  for (const q of [p.list, p.tiles, p.chart, p.groups]) {
    expect(q).not.toHaveProperty('event')
    expect(q).not.toHaveProperty('event_impact')
  }
  expect(canonicalCalls({ event: '', event_impact: '' }, NOW)).toEqual({})
  expect(canonicalCalls({ period: 'all' }, NOW)).toEqual({ period: 'all' })
  expect(canonicalCalls(canonicalCalls({ period: 'all' }, NOW), NOW)).toEqual({ period: 'all' })
  expect(plan({ period: 'all' }).list).toMatchObject({ period: 'all' })
})

test('the running list and its count carry the event without a time key', () => {
  const p = plan({ event: EVENT, result: 'running' })
  expect(p.list).toEqual({ segment: 'running', event: EVENT, limit: 100 })
  expect(p.runningCount).toEqual({ segment: 'running', limit: 1, event: EVENT })
})

test('a value the gateway would refuse blocks the page and stays in the address', () => {
  for (const a of [{ event: 'x' }, { event_impact: 'bad' }, { event: 'none', event_impact: 'moved' }]) {
    const p = plan(a)
    expect(p.blocked, JSON.stringify(a)).not.toBeNull()
    expect(p.list).toBeNull()
    expect(canonicalCalls(a, NOW)).toMatchObject(a)
  }
})

test('a span wins over period=all, as it does over every period', () => {
  expect(plan({ period: 'all', from: NOW - 1000, to: NOW }).list).toHaveProperty('start_time')
})

test('the projects the configuration names: with rules or reported by a key, each once and in order', () => {
  const key = (id: string, projects: string[]) => ({ id, projects, byok: false, no_project: null, source: 'file', origin: 'config' as const })
  const rules = (name: string) => ({ name, origin: 'config' as const, policy: null, deadline: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, models: null, accounts: null })
  expect(projectNames({ projects: [rules('eval'), rules('alpha')], keys: [key('a', ['alpha', 'beta']), key('b', [])] })).toEqual(['alpha', 'beta', 'eval'])
  expect(projectNames({ projects: [], keys: [] })).toEqual([])
})

test('the pricing filters and sorts of an address reach the finished list, and a running list takes none of them', () => {
  const asked = { pricing_status: 'unpriced', cost_missing: 1, list_unpriced: 'true', sort_by: 'cost', order: 'asc' }
  const sent = { pricing_status: 'unpriced', cost_missing: true, list_unpriced: true }
  expect(plan(asked).list).toMatchObject({ ...sent, sort_by: 'cost', order: 'asc' })
  expect(plan(asked).chart).toMatchObject(sent)
  expect(plan(asked).runningCount).toEqual({ segment: 'running', limit: 1 })
  expect(canonicalCalls(asked, NOW)).toEqual({ ...sent, sort_by: 'cost', order: 'asc' })
  expect(plan({ sort_by: 'list_cost' }).list).toMatchObject({ sort_by: 'list_cost' })
  expect(plan({ result: 'running', sort_by: 'cost' }).list).not.toHaveProperty('sort_by')
  expect(plan({ pricing_status: 'free' }).blocked).toEqual({ kind: 'filter', key: 'pricing_status' })
  for (const key of Object.keys(sent)) expect(key in tilePatch('running'), key).toBe(true)
})

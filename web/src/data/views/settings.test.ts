import { expect, test } from 'vitest'
import type { Config, FailureRule, Plugins, PolicyTable } from '../contract'
import { byokOf, clauseOf, comparedCards, formatInstant, keyListing, parseGoDuration, policyCards, policyRows, POLICY_FIELDS, processFacts, slotRows, SLOT_ORDER, TRAITS } from './settings'

const EMPTY: PolicyTable = { retry_budget: null, max_rounds: null, backoff_base: null, backoff_max: null, round_wait_max: null, stall: null, deadline: null, fallback: null, on_full: null, pushback: null, unreached: null, transient: null, source_dead: null, request_rejected: null }
const rule = (retry: boolean, count: boolean, max_failures: string): FailureRule => ({ retry, count, max_failures })
const FULL: PolicyTable = { retry_budget: '6', max_rounds: '3', backoff_base: '1s', backoff_max: '1m30s', round_wait_max: '2m', stall: '45s', deadline: '10m', fallback: true, on_full: 'wait', pushback: rule(true, false, 'unlimited'), unreached: rule(true, true, '3'), transient: rule(true, true, '4'), source_dead: rule(false, true, '1'), request_rejected: rule(false, false, '1') }

const model = (name: string, fallback: string[], policy = 'standard', policies: string[] | null = null): Config['models'][number] => ({ model: name, strategy: null, fallback, policy, policies })
const mode = (name: string, table: PolicyTable, base: string | null = null): Config['policies'][number] => ({ name, base, builtin: true, plugin: null, table })

test('go durations parse to milliseconds, anything else does not', () => {
  expect(parseGoDuration('90s')).toBe(90_000)
  expect(parseGoDuration('1m30s')).toBe(90_000)
  expect(parseGoDuration('2h')).toBe(7_200_000)
  expect(parseGoDuration('0s')).toBe(0)
  expect(parseGoDuration('250ms')).toBe(250)
  expect(parseGoDuration('soon')).toBeNull()
  expect(parseGoDuration('')).toBeNull()
  expect(parseGoDuration('5 m')).toBeNull()
})

test('a mode has one clause for each of the fourteen parameters', () => {
  const [card] = policyCards({ policies: [mode('standard', FULL)], models: [] })
  expect(card?.clauses.map((c) => c.field)).toEqual([...POLICY_FIELDS])
  expect(POLICY_FIELDS).toHaveLength(14)
  expect(card?.clauses.map((c) => c.key)).toEqual(['retry_budget', 'max_rounds', 'backoff_base', 'backoff_max', 'round_wait_max', 'stall', 'deadline', 'fallback_on', 'on_full_wait', 'rule', 'rule', 'rule', 'rule', 'rule'])
  expect(card?.clauses[3]?.value).toEqual({ kind: 'dur', ms: 90_000 })
  expect(card?.clauses[0]?.value).toEqual({ kind: 'count', n: '6' })
})

test('an unset parameter reads as the call kind default and carries no number, save the three the engine fills in: the stall window, on_full and fallback', () => {
  const [card] = policyCards({ policies: [mode('online', EMPTY, 'standard')], models: [] })
  expect(card?.base).toBe('standard')
  expect(card?.clauses).toHaveLength(14)
  const filled = ['stall', 'on_full', 'fallback']
  for (const c of card?.clauses.filter((x) => !filled.includes(x.field)) ?? []) expect(c).toMatchObject({ key: 'default', value: null, rule: null, raw: 'null' })
  expect([clauseOf('stall', EMPTY), clauseOf('on_full', EMPTY), clauseOf('fallback', EMPTY)]).toMatchObject([
    { key: 'stall_unset', value: { kind: 'dur', ms: 300_000 }, raw: 'null' },
    { key: 'on_full_unset', value: null, raw: 'null' },
    { key: 'fallback_unset', value: null, raw: 'null' },
  ])
})

test('the words for the special values of each parameter', () => {
  expect(clauseOf('retry_budget', { ...EMPTY, retry_budget: 'unlimited' }).key).toBe('retry_budget_unlimited')
  expect(clauseOf('max_rounds', { ...EMPTY, max_rounds: 'unlimited' }).key).toBe('max_rounds_unlimited')
  expect(clauseOf('round_wait_max', { ...EMPTY, round_wait_max: 'stall' }).key).toBe('round_wait_stall')
  expect(clauseOf('deadline', { ...EMPTY, deadline: 'none' }).key).toBe('deadline_none')
  expect(clauseOf('deadline', { ...EMPTY, deadline: '0s' }).value).toEqual({ kind: 'dur', ms: 0 })
  expect(clauseOf('fallback', { ...EMPTY, fallback: false }).key).toBe('fallback_off')
  expect(clauseOf('on_full', { ...EMPTY, on_full: 'end' }).key).toBe('on_full_end')
  expect(clauseOf('stall', { ...EMPTY, stall: 'soon' }).value).toEqual({ kind: 'raw', text: 'soon' })
})

test('a failure rule keeps its three parts, an unlimited cap among them', () => {
  expect(clauseOf('pushback', FULL).rule).toEqual({ retry: true, count: false, max: { kind: 'unlimited' } })
  expect(clauseOf('unreached', FULL).rule).toEqual({ retry: true, count: true, max: { kind: 'count', n: '3' } })
  expect(clauseOf('request_rejected', FULL).rule).toEqual({ retry: false, count: false, max: { kind: 'count', n: '1' } })
})

test('a written value is given back as the configuration writes it, a rule in one line', () => {
  expect(['stall', 'fallback', 'on_full', 'pushback', 'unreached'].map((field) => clauseOf(field as (typeof POLICY_FIELDS)[number], FULL).raw)).toEqual(['45s', 'true', 'wait', '{retry: true, count: false, max_failures: unlimited}', '{retry: true, count: true, max_failures: 3}'])
})

test('a mode that says it may switch model lists the fallbacks of the models that may use it; none for a mode that says no or says nothing, no usage or call counts', () => {
  const models = [model('glm-5.3', ['MiniMax-M3']), model('plain', []), model('narrow', ['x'], 'online', ['online']), model('wide', ['y'], 'standard', ['standard', 'online'])]
  const cards = policyCards({ models, policies: [mode('standard', FULL), mode('online', { ...FULL, fallback: false }, 'standard'), mode('later', EMPTY, 'standard'), mode('narrow-only', { ...FULL, fallback: true }, 'standard')] })
  expect(cards[0]?.fallbacks).toEqual([{ model: 'glm-5.3', fallback: ['MiniMax-M3'] }, { model: 'wide', fallback: ['y'] }])
  expect(cards[1]?.fallbacks).toEqual([])
  expect(cards[2]?.fallbacks, 'an unset fallback never switches').toEqual([])
  expect(cards[3]?.fallbacks.map((f) => f.model)).toEqual(['glm-5.3'])
  expect(Object.keys(cards[0] ?? {}).sort()).toEqual(['base', 'builtin', 'clauses', 'fallbacks', 'name', 'plugin'])
})

test('side by side, a row differs when the modes do different things there, not when they only write the same thing differently', () => {
  const rows = policyRows(policyCards({ models: [], policies: [mode('a', { ...FULL, stall: '5m0s', on_full: 'end', source_dead: rule(false, true, '1') }), mode('b', { ...FULL, stall: null, on_full: null, source_dead: rule(false, false, 'unlimited'), max_rounds: null, unreached: rule(true, false, '3') }, 'a')] }))
  expect(rows.map((r) => r.field)).toEqual([...POLICY_FIELDS])
  expect(rows.map((r) => r.cells.length)).toEqual(Array(14).fill(2))
  expect(rows.filter((r) => r.differs).map((r) => r.field)).toEqual(['max_rounds', 'unreached'])
  expect(policyRows(policyCards({ models: [], policies: [mode('only', FULL)] })).some((r) => r.differs)).toBe(false)
})

test('a written value that is what the engine does anyway is no difference from an unset one', () => {
  const differing = (a: Partial<PolicyTable>, b: Partial<PolicyTable>) =>
    policyRows(policyCards({ models: [], policies: [mode('a', { ...EMPTY, deadline: '1m', ...a }), mode('b', { ...EMPTY, deadline: '1m', ...b })] })).filter((r) => r.differs).map((r) => r.field)
  expect(differing({ fallback: false, on_full: 'end', stall: '300s' }, {})).toEqual([])
  expect(differing({ fallback: true, on_full: 'wait', stall: '30m' }, {})).toEqual(['stall', 'fallback', 'on_full'])
})

test('a mode that sets nothing is left out of the comparison while two others remain, and only then', () => {
  const [a, b, bare] = policyCards({ models: [], policies: [mode('a', FULL), mode('b', { ...FULL, max_rounds: '9' }), mode('standard', EMPTY)] })
  expect(comparedCards([a, bare, b])).toEqual([a, b])
  expect(policyRows([a, bare, b]).filter((r) => r.differs).map((r) => r.field)).toEqual(['max_rounds'])
  expect(policyRows([a, bare, b])[0]?.cells, 'its cells stay').toHaveLength(3)
  expect(comparedCards([a, bare])).toEqual([a, bare])
  expect(comparedCards([bare, bare])).toEqual([bare, bare])
})

test('the four parameters of a mode’s card are parameters of the table', () => {
  expect(TRAITS).toEqual(['max_rounds', 'stall', 'on_full', 'fallback'])
  expect(TRAITS.every((field) => POLICY_FIELDS.includes(field))).toBe(true)
})

test('byok is allowed only when the gateway and the key both allow it', () => {
  expect(byokOf(true, true)).toEqual({ allowed: true, blocked: null })
  expect(byokOf(true, false)).toEqual({ allowed: false, blocked: 'key' })
  expect(byokOf(false, true)).toEqual({ allowed: false, blocked: 'gateway' })
  expect(byokOf(false, false)).toEqual({ allowed: false, blocked: 'gateway' })
})

const KEYS = { keys_listed: true, keys_complete: true, keys_error: null, byok: true, keys: [{ id: 'a', projects: ['p1', 'p2'], byok: true, no_project: null, source: 'file', origin: 'config' as const }, { id: 'b', projects: [], byok: false, no_project: null, source: 'file', origin: 'config' as const }, { id: 'a', projects: ['p3'], byok: false, no_project: null, source: 'other', origin: 'config' as const }] } satisfies Parameters<typeof keyListing>[0]

test('the key table takes calls from the key_id grouping and keeps equal ids apart', () => {
  const listing = keyListing(KEYS, { groups: [{ key: 'a', calls: 12 }, { key: null, calls: 7 }] })
  expect(listing.kind).toBe('listed')
  if (listing.kind !== 'listed') return
  expect(listing.rows.map((r) => [r.rowKey, r.calls])).toEqual([['a#0', 12], ['b#1', 0], ['a#2', 12]])
  expect(listing.rows[0]?.byok.allowed).toBe(true)
  expect(listing.rows[2]?.byok).toEqual({ allowed: false, blocked: 'key' })
  expect(listing.rows[0]?.projects).toEqual(['p1', 'p2'])
  expect(listing.rows[1]?.projects).toEqual([])
})

test('without the grouping the calls are unknown, not zero', () => {
  const listing = keyListing(KEYS, undefined)
  expect(listing.kind === 'listed' && listing.rows.map((r) => r.calls)).toEqual([null, null, null])
})

test('an unlisted key list says why; an incomplete one says so; an empty one is just empty', () => {
  for (const error of ['no_service', 'interface_mismatch', 'failed'] as const) expect(keyListing({ ...KEYS, keys: [], keys_listed: false, keys_complete: false, keys_error: error }, undefined)).toEqual({ kind: 'unlisted', error })
  expect(keyListing({ ...KEYS, keys: [], keys_listed: false, keys_error: null }, undefined)).toEqual({ kind: 'unlisted', error: 'unknown' })
  expect(keyListing({ ...KEYS, keys_complete: false }, undefined)).toMatchObject({ kind: 'listed', complete: false })
  expect(keyListing({ ...KEYS, keys: [] }, undefined)).toEqual({ kind: 'listed', complete: true, rows: [] })
})

const slot = (name: string, onPath: boolean, ids: string[]): Plugins['slots'][number] => ({ slot: name as Plugins['slots'][number]['slot'], on_path: onPath, plugins: ids.map((id) => ({ id, builtin: true, enabled: true })) })

test('the slots come in the fixed order, whatever order the answer gave', () => {
  const shuffled = [...SLOT_ORDER].reverse().map((s) => slot(s, true, [`${s}/one`]))
  expect(slotRows({ slots: shuffled }).map((s) => s.slot)).toEqual([...SLOT_ORDER])
  expect(SLOT_ORDER).toHaveLength(14)
})

test('a slot the console does not know keeps its place after the known ones', () => {
  const rows = slotRows({ slots: [slot('mystery', false, []), slot('api', false, []), slot('ingress', true, [])] })
  expect(rows.map((s) => s.slot)).toEqual(['ingress', 'api', 'mystery'])
})

test('a plugin that declares several slots is listed in each; systemone is never listed', () => {
  const rows = slotRows({ slots: [slot('observer', false, ['shared/x', 'typesafe-systemone']), slot('sink', false, ['shared/x', 'systemone', 'sink/systemone', 'sink/log'])] })
  expect(rows.find((r) => r.slot === 'observer')?.plugins.map((p) => p.id)).toEqual(['shared/x'])
  expect(rows.find((r) => r.slot === 'sink')?.plugins.map((p) => p.id)).toEqual(['shared/x', 'sink/log'])
  expect(rows[0]?.plugins[0]).toEqual({ id: 'shared/x', builtin: true, enabled: true })
  expect(Object.keys(rows[0]?.plugins[0] ?? {}).sort()).toEqual(['builtin', 'enabled', 'id'])
})

test('instants keep nine digits out of the request and show as the reader clock', () => {
  const nine = '2026-12-16T08:00:00.123456789Z'
  expect(formatInstant(nine, 'en', 'UTC')).toMatch(/12\/16\/2026.*08:00:00/)
  expect(formatInstant(nine, 'zh-CN', 'Asia/Shanghai')).toMatch(/2026\/12\/16.*16:00:00/)
  expect(formatInstant('not a time', 'en')).toBe('not a time')
  expect(processFacts({ version: 'v1.2', process_start: nine }, 'en', 'UTC')).toMatchObject({ version: 'v1.2' })
})

test('the counts of the key table say what they cover: no ledger leaves them unknown, a clipped one names the part', () => {
  const w = { from: '2026-12-16T00:00:00.000000000Z', to: '2026-12-17T00:00:00.000000000Z' }
  const rows = (window: typeof w & { clipped: boolean }) => keyListing(KEYS, { window, groups: [] })
  expect(rows({ ...w, clipped: false })).toMatchObject({ cover: { kind: 'full' }, rows: [{ calls: 0 }, { calls: 0 }, { calls: 0 }] })
  expect(rows({ ...w, clipped: true })).toMatchObject({ cover: { kind: 'clipped', from: w.from } })
  expect(rows({ from: w.to, to: w.to, clipped: false })).toMatchObject({ cover: { kind: 'empty' }, rows: [{ calls: null }, { calls: null }, { calls: null }] })
})

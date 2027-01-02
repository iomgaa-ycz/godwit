import '../../i18n'
import i18n from 'i18next'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { expect, test } from 'vitest'
import { BalanceLine, MeterCell } from '../../components/data/QuotaMeter'
import { createWorld } from '../../mock/contract/world'
import type { AccountRow, AccountState, PresetView, StateReason } from '../contract'
import {
  breakerOutcome,
  bucketOf,
  countBuckets,
  downGroups,
  extraOpsOf,
  foldAccounts,
  foldModels,
  groupAccounts,
  KNOWN_REASONS,
  KNOWN_STATES,
  manualEntry,
  meteringOf,
  needsPresets,
  opsOf,
  otherModelNames,
  otherModels,
  poolOf,
  PRESET_NAMES,
  presetMap,
  primaryOf,
  safeUrl,
  stateWords,
  vendorOf,
} from './accounts'

const STATES: Record<AccountState, true> = { locked: true, balance_exhausted: true, quota_exhausted: true, breaker_open: true, half_open: true, cooling: true, low_balance: true, quota_tight: true, normal: true }
const REASONS: Record<StateReason, true> = { rate_limit: true, quota: true, source_dead: true, translation: true, model_unserved: true, other: true, credential_locked: true, breaker: true, balance_low: true, balance_exhausted: true, quota_tight: true, quota_window: true }
const ALL_STATES = Object.keys(STATES) as AccountState[]
const ALL_REASONS = Object.keys(REASONS) as StateReason[]
const future = <T>(word: string): T => JSON.parse(JSON.stringify(word))

const { accounts: POOL } = await createWorld().accounts()
const base = POOL[0] as AccountRow
const mk = (over: Partial<AccountRow>): AccountRow => ({ ...base, ...over })
const PRESETS_FIRST = (await createWorld().presets()).presets[0] as PresetView
const preset = (top_up_url: string | null): Pick<PresetView, 'top_up_url'> => ({ top_up_url })
const RESTING = new Set<AccountState>(['cooling', 'breaker_open', 'half_open', 'quota_exhausted'])

test('the state and reason words the console knows are exactly the contract vocabulary', () => {
  expect([...KNOWN_STATES].sort()).toEqual([...ALL_STATES].sort())
  expect([...KNOWN_REASONS].sort()).toEqual([...ALL_REASONS].sort())
  expect(ALL_REASONS).toHaveLength(12)
})

test('the bucket follows needs_person first, then self-recovering or non-callable states, for every state', () => {
  for (const state of ALL_STATES) {
    expect(bucketOf({ state, needs_person: true, callable: true }), `${state}+needs`).toBe('attention')
    expect(bucketOf({ state, needs_person: true, callable: false }), `${state}+needs+down`).toBe('attention')
    expect(bucketOf({ state, needs_person: false, callable: true }), state).toBe(RESTING.has(state) ? 'resting' : 'normal')
    expect(bucketOf({ state, needs_person: false, callable: false }), `${state}+down`).toBe('resting')
  }
  expect(bucketOf({ state: 'locked', needs_person: false, callable: true })).toBe('normal')
  expect(bucketOf({ state: 'low_balance', needs_person: false, callable: true })).toBe('normal')
  expect(bucketOf({ state: 'quota_tight', needs_person: false, callable: true })).toBe('normal')
  expect(bucketOf({ state: future<AccountState>('hibernating'), needs_person: false, callable: true })).toBe('normal')
  expect(
    countBuckets([
      mk({ state: 'cooling', needs_person: true, callable: false }),
      mk({ state: 'cooling', needs_person: false, callable: false }),
      mk({ state: 'normal', needs_person: false, callable: false }),
      mk({ state: 'normal', needs_person: false, callable: true }),
    ]),
  ).toEqual({ normal: 1, resting: 2, attention: 1 })
})

test('every reason has words, other and a missing one say nothing more than the state, unknown values stay as sent', () => {
  for (const reason of ALL_REASONS) {
    const w = stateWords({ state: 'cooling', state_reason: reason, recovers_at: null })
    expect(w.reasonKnown).toBe(true)
    expect(w.reason).toBe(reason === 'other' ? null : reason)
  }
  expect(stateWords({ state: 'cooling', state_reason: null, recovers_at: null }).reason).toBeNull()
  const odd = stateWords({ state: future<AccountState>('hibernating'), state_reason: future<StateReason>('solar_flare'), recovers_at: null })
  expect(odd).toMatchObject({ state: 'hibernating', stateKnown: false, reason: 'solar_flare', reasonKnown: false })
  for (const state of ALL_STATES) expect(stateWords({ state, state_reason: null, recovers_at: null }).stateKnown).toBe(true)
})

test('a rate-limit cooling says when it ends only when it knows', () => {
  const at = '2026-12-17T09:00:00Z'
  expect(stateWords({ state: 'cooling', state_reason: 'rate_limit', recovers_at: at }).rateLimited).toBe(true)
  expect(stateWords({ state: 'cooling', state_reason: 'rate_limit', recovers_at: null }).rateLimited).toBe(false)
  expect(stateWords({ state: 'cooling', state_reason: 'quota', recovers_at: at }).rateLimited).toBe(false)
  expect(stateWords({ state: 'breaker_open', state_reason: 'rate_limit', recovers_at: at }).rateLimited).toBe(false)
})

test('only http and https open as links', () => {
  expect(safeUrl('https://platform.deepseek.com/top_up')).toBe('https://platform.deepseek.com/top_up')
  expect(safeUrl('http://127.0.0.1:8080/x')).toBe('http://127.0.0.1:8080/x')
  for (const bad of ['javascript:alert(1)', 'data:text/html,x', 'ftp://h/x', '/relative', 'not a url', '', null, undefined]) expect(safeUrl(bad), String(bad)).toBeNull()
})

test('the manual entry comes from needs_person, the lock and the top-up link only', () => {
  const needy = { needs_person: true, credential_locked: false, adapter: 'openai-compat' }
  expect(manualEntry({ ...needy, needs_person: false }, preset('https://pay.example.com/'))).toBeNull()
  expect(manualEntry({ ...needy, credential_locked: true }, null)).toEqual({ kind: 'edit' })
  expect(manualEntry({ ...needy, credential_locked: true, adapter: 'codex' }, null)).toEqual({ kind: 'relogin' })
  expect(manualEntry(needy, preset('https://pay.example.com/'))).toEqual({ kind: 'top_up', url: 'https://pay.example.com/' })
  expect(manualEntry(needy, preset(null))).toEqual({ kind: 'config' })
  expect(manualEntry(needy, null)).toEqual({ kind: 'config' })
  expect(manualEntry(needy, undefined)).toEqual({ kind: 'config' })
  expect(manualEntry(needy, preset('javascript:alert(1)'))).toEqual({ kind: 'config' })
})

test('operator actions follow the state and can_restore_quota, never needs_person', () => {
  for (const state of ALL_STATES)
    for (const can of [true, false]) {
      const expected = state === 'cooling' ? ['clear_cooldown'] : state === 'quota_exhausted' && can ? ['restore_quota'] : state === 'breaker_open' ? ['reset_breaker'] : []
      expect(opsOf({ state, can_restore_quota: can }), `${state}/${can}`).toEqual(expected)
    }
})

test('a breaker that was not open says whether a probe is running or nothing was wrong', () => {
  const after = (reset: boolean, state: AccountRow['breaker']['state']) => breakerOutcome({ reset, breaker: { ...base.breaker, state } })
  expect([after(true, 'open'), after(false, 'half_open'), after(false, 'closed')]).toEqual(['reset', 'probing', 'none'])
  expect((['reset', 'probing', 'none'] as const).map((o) => i18n.t(`action.breaker.${o}`))).toEqual(['已解除熔断，进入试探：下一次调用先试这个账号', '这个账号已经在试探', '这个账号没有熔断'])
})

test('a cooling account that needs a person has both entries and its one button is the manual one', () => {
  const lowBalance = mk({ state: 'cooling', needs_person: true, credential_locked: false, preset: 'deepseek' })
  expect(opsOf(lowBalance)).toEqual(['clear_cooldown'])
  expect(manualEntry(lowBalance, preset('https://platform.deepseek.com/top_up'))).toMatchObject({ kind: 'top_up' })
  expect(primaryOf(lowBalance, preset('https://platform.deepseek.com/top_up'))).toEqual({ manual: { kind: 'top_up', url: 'https://platform.deepseek.com/top_up' } })
  expect(primaryOf(mk({ state: 'cooling', needs_person: false }), null)).toEqual({ ops: 'clear_cooldown' })
  expect(primaryOf(mk({ state: 'normal', needs_person: false, can_restore_quota: true }), null)).toBeNull()
  expect(extraOpsOf(lowBalance, preset(null))).toBe('clear_cooldown')
  expect(extraOpsOf(mk({ state: 'cooling', needs_person: false }), null)).toBeNull()
  expect(extraOpsOf(mk({ state: 'low_balance', needs_person: true, credential_locked: false }), null)).toBeNull()
  const openBreaker = mk({ state: 'breaker_open', needs_person: true, credential_locked: false, preset: 'deepseek' })
  expect([primaryOf(openBreaker, preset(null)), extraOpsOf(openBreaker, preset(null))]).toEqual([{ manual: { kind: 'config' } }, 'reset_breaker'])
  expect(primaryOf(mk({ state: 'breaker_open', needs_person: false }), null)).toEqual({ ops: 'reset_breaker' })
  expect(primaryOf(mk({ state: 'half_open', needs_person: false }), null)).toBeNull()
})

test('the meter kind follows the preset; a custom endpoint has none, an unread preset is unknown; a meter without a reading needs its preset read', () => {
  const presets = presetMap([{ ...PRESETS_FIRST, id: 'q', metering: 'quota' }])
  expect([meteringOf({ preset: null }, presets), meteringOf({ preset: 'q' }, presets), meteringOf({ preset: 'q' }, presetMap(undefined)), meteringOf({ preset: 'nope' }, presets)]).toEqual(['none', 'quota', 'unknown', 'unknown'])
  expect(needsPresets([mk({ preset: 'q', quota: null, needs_person: false })])).toBe(true)
  expect(needsPresets([mk({ preset: null, quota: null, needs_person: false })])).toBe(false)
  expect(needsPresets([mk({ preset: 'q', quota: { windows: [], balances: [], observed_at: null }, needs_person: false })])).toBe(true)
  expect(needsPresets([mk({ preset: 'q', quota: { windows: [{ name: '5h', used_percent: 1, resets_at: null, span_seconds: null }], observed_at: null }, needs_person: false })])).toBe(false)
})

test('the whole table: at most one primary button, and which one is decided by the two separate rules', () => {
  for (const state of ALL_STATES)
    for (const needs_person of [true, false])
      for (const locked of [true, false])
        for (const can_restore_quota of [true, false])
          for (const url of ['https://pay.example.com/', null]) {
            const a = mk({ state, needs_person, credential_locked: locked, can_restore_quota, adapter: 'openai-compat' })
            const primary = primaryOf(a, preset(url))
            const label = `${state}/${needs_person}/${locked}/${can_restore_quota}/${url}`
            if (needs_person) expect(primary, label).toEqual({ manual: manualEntry(a, preset(url)) })
            else if (opsOf(a).length > 0) expect(primary, label).toEqual({ ops: opsOf(a)[0] })
            else expect(primary, label).toBeNull()
            if (primary && 'manual' in primary && primary.manual.kind === 'top_up') expect(url).not.toBeNull()
          }
})

test('the vendor icon comes from the preset id; custom endpoints and unknown presets have none', () => {
  expect(vendorOf('glm-coding-intl')).toBe('zhipu')
  expect(vendorOf('minimax-token')).toBe('minimax')
  expect(vendorOf('deepseek')).toBe('deepseek')
  expect(vendorOf('qwen')).toBe('qwen')
  expect(vendorOf('bailian-x')).toBe('qwen')
  for (const id of ['codex', 'openai', 'anthropic'] as const) expect(vendorOf(id)).toBe(id)
  for (const id of ['kimi-code', 'openai-foo', null]) expect(vendorOf(id), String(id)).toBeNull()
})

test('pool arithmetic: active, capacity, free; 0 capacity is no cap; over the cap leaves none', () => {
  const pool = (active: number, max: number) => poolOf({ admission: { active, queued: 7 }, limits: { ...base.limits, max_concurrency: max } })
  expect(pool(3, 4)).toEqual({ active: 3, capacity: 4, free: 1 })
  expect(pool(0, 4).free).toBe(4)
  expect(pool(4, 4).free).toBe(0)
  expect(pool(6, 4)).toEqual({ active: 6, capacity: 4, free: 0 })
  expect(pool(2, 0)).toEqual({ active: 2, capacity: 0, free: null })
})

test('every account sits in exactly one group: configured models first, other models by name, the unnamed last, no sums', () => {
  const rows = [
    mk({ id: 'a', models: ['zeta', 'glm'], callable: true, auto_models: false }),
    mk({ id: 'b', models: ['glm'], callable: false, auto_models: false }),
    mk({ id: 'c', models: ['alpha'], callable: true, auto_models: false }),
    mk({ id: 'd', models: [], auto_models: false, discovery: null, callable: false }),
    mk({ id: 'e', models: [], auto_models: true, discovery: null, callable: false }),
    mk({ id: 'f', models: [], auto_models: true, callable: false, discovery: { models: null, fetched_at: '2026-12-17T08:00:00Z', attempted_at: null, last_error: null, last_error_status: null } }),
  ]
  const groups = groupAccounts(rows, ['glm'])
  expect(groups.map((g) => [g.key, g.kind, g.rows.map((r) => r.id), g.callable])).toEqual([
    ['glm', 'model', ['a', 'b'], 1],
    ['alpha', 'model', ['c'], 1],
    ['undiscovered', 'undiscovered', ['e'], 0],
    ['none', 'none', ['d', 'f'], 0],
  ])
  expect(groups.flatMap((g) => g.rows)).toHaveLength(rows.length)
  expect(otherModels(rows[0] as AccountRow, 'glm')).toBe(1)
  expect(otherModels(rows[1] as AccountRow, 'glm')).toBe(0)
})

test('the other models of an account are named once each, as first spelt, without the one it is shown under', () => {
  expect(otherModelNames(mk({ models: ['GLM-5.3', 'glm-air', 'Glm-Air', 'glm-5.3 ', 'glm-4'] }), 'glm-5.3')).toEqual(['glm-air', 'glm-4'])
  expect(otherModelNames(mk({ models: ['glm-5.3'] }), 'GLM-5.3')).toEqual([])
})

test('a model is out when the gateway says no account serves it, whatever the accounts grouped under it say; unread, the group speaks for itself', () => {
  const groups = groupAccounts([mk({ id: 'a-1', models: ['glm-5.3'], callable: false }), mk({ id: 'a-2', models: ['deepseek-v4', 'GLM-5.3'], callable: true }), mk({ id: 'a-3', models: ['qwen3'], callable: true }), mk({ id: 'a-4', models: [], auto_models: false, callable: false })], ['qwen3', 'deepseek-v4', 'glm-5.3'])
  const ids = (without?: string[]) => [...downGroups(groups, without)]
  expect(ids([])).toEqual([])
  expect(ids(['Qwen3', 'not-in-the-pool'])).toEqual(['model:QWEN3'])
  expect(ids(['glm-5.3'])).toEqual(['model:GLM-5.3'])
  expect(ids()).toEqual(['model:GLM-5.3', 'none'])
})

test('the models in trouble stand first at any number of models: the ones no account serves, then the ones with an account out, each in the order of the table; past eight the rest folds, and the fold counts those in trouble', () => {
  const model = (i: number, over: Partial<AccountRow> = {}) => mk({ id: `a-${i}`, models: [`m-${String(i).padStart(2, '0')}`], state: 'normal', needs_person: false, callable: true, auto_models: false, ...over })
  const names = (groups: readonly { key: string }[]) => groups.map((g) => Number(g.key.slice(2)))
  const down = { state: 'locked', needs_person: true, callable: false } as const
  const resting = { state: 'cooling', needs_person: false, callable: false } as const
  const few = groupAccounts([model(0), model(1, resting), model(2), model(3, down), model(4), model(5, resting)], [])
  const order = (without: string[]) => names(foldModels(few, downGroups(few, without)).shown)
  expect(order([])).toEqual([1, 3, 5, 0, 2, 4])
  expect(order(['m-05', 'm-04'])).toEqual([4, 5, 1, 3, 0, 2])
  expect(foldModels(few, new Set())).toMatchObject({ rest: [], troubled: 0 })
  const busy = groupAccounts([model(0), model(1, { admission: { active: 9, queued: 4 } })], [])
  expect(names(foldModels(busy, new Set()).shown)).toEqual([0, 1])
  const rows = [...Array(12).keys()].map((i) => model(i, i === 11 ? down : i === 9 ? resting : {}))
  const twelve = groupAccounts([...rows, mk({ ...rows[9], id: 'b-9', state: 'normal', callable: true })], [])
  const fold = foldModels(twelve, downGroups(twelve, ['m-11']))
  expect([names(fold.shown), names(fold.rest), fold.troubled]).toEqual([[11, 9, 0, 1, 2, 3, 4, 5], [6, 7, 8, 10], 0])
  expect(foldModels(twelve, downGroups(twelve, ['m-11']), 1)).toMatchObject({ troubled: 1 })
})

test('the troubled accounts of a model stand first, the others in the order of the table whatever their load; past ten the busy stay and idle ones fold away', () => {
  const row = (i: number, over: Partial<AccountRow> = {}) => mk({ id: `a-${i}`, state: 'normal', needs_person: false, callable: true, admission: { active: 0, queued: 0 }, ...over })
  const ids = (rows: readonly AccountRow[]) => rows.map((r) => Number(r.id.slice(2)))
  const busy = { admission: { active: 2, queued: 0 } }
  const ten = [...Array(10).keys()].map((i) => row(i))
  expect(foldAccounts(ten)).toEqual({ shown: ten, hidden: 0, idle: true })
  const loaded = ten.map((a, i) => (i === 7 ? { ...a, ...busy } : a))
  expect(foldAccounts(loaded).shown).toEqual(loaded)
  const some = ten.map((a, i) => (i === 6 ? { ...a, state: 'cooling' as const, callable: false } : a))
  expect(ids(foldAccounts(some).shown)).toEqual([6, 0, 1, 2, 3, 4, 5, 7, 8, 9])
  const mixed = [...Array(13).keys()].map((i) => row(i, i === 12 ? { state: 'cooling', callable: false } : i === 11 ? busy : {}))
  const fold = foldAccounts(mixed)
  expect([ids(fold.shown), fold.hidden, fold.idle]).toEqual([[12, 0, 1, 2, 3, 4, 5, 6, 7, 11], 3, true])
  expect(foldAccounts([...Array(12).keys()].map((i) => row(i, busy)))).toMatchObject({ hidden: 2, idle: false })
})

test('presets are read only for a row that needs a person for a reason other than a lock', () => {
  const needy = mk({ preset: 'deepseek', needs_person: true, credential_locked: false })
  expect(needsPresets(undefined)).toBe(false)
  expect(needsPresets([needy])).toBe(true)
  expect(needsPresets([mk({ ...needy, credential_locked: true }), mk({ ...needy, preset: null }), mk({ ...needy, needs_person: false })])).toBe(false)
  expect([...presetMap([{ ...(PRESETS_FIRST), id: 'x' }]).keys()]).toEqual(['x'])
  expect(presetMap(undefined).size).toBe(0)
})

test('the names kept for the presets are those the gateway sends', () => {
  const sent = JSON.parse(readFileSync(join(process.cwd(), '..', 'api/admin/cases/presets-success.json'), 'utf8')) as { expect: { body: { presets: PresetView[] } } }
  expect([...PRESET_NAMES]).toEqual(sent.expect.body.presets.map((p) => [p.id, p.description]))
})

test('balances reach the page as the gateway wrote them, per currency, never converted', () => {
  const html = (amount: string, currency = 'CNY', low = false) => renderToStaticMarkup(createElement(BalanceLine, { amount, currency, low }))
  for (const amount of ['0.10', '-3', '12345678901234567890.5', '0.00']) expect(html(amount)).toContain(`CNY ${amount}`)
  expect(html('1', 'USD')).toContain('USD 1')
  const quota = (balances: { currency: string; total: string; granted: string; topped_up: string }[]) => ({ windows: [], balances, observed_at: '2026-12-17T08:00:00Z' })
  const two = renderToStaticMarkup(createElement(MeterCell, { account: { state: 'normal', quota: quota([{ currency: 'CNY', total: '0.10', granted: '0', topped_up: '0.10' }, { currency: 'USD', total: '2', granted: '0', topped_up: '2' }]) } }))
  expect(two).toContain('CNY 0.10')
  expect(two).not.toMatch(/2\.1|CNY 2|USD 0/)
  const none = renderToStaticMarkup(createElement(MeterCell, { account: { state: 'normal', quota: null } }))
  expect(none).toContain('nometer')
  expect(none).not.toContain('CNY')
  const windows = renderToStaticMarkup(createElement(MeterCell, { account: { state: 'normal', quota: { windows: [{ name: '5h', used_percent: 42, resets_at: '2026-12-17T09:00:00Z', span_seconds: 18000 }], observed_at: '2026-12-17T08:00:00Z' } } }))
  expect(windows).toContain('42%')
})

test('a model is the same model whatever its case or end spaces, as the gateway keys it; the configured spelling labels the group', () => {
  const rows = [
    mk({ id: 'a', models: ['Alpha', 'BETA'], callable: true, auto_models: false }),
    mk({ id: 'b', models: [' beta\t'], callable: true, auto_models: false }),
    mk({ id: 'c', models: ['Kelvin', 'KELVIN'], callable: false, auto_models: false }),
  ]
  const groups = groupAccounts(rows, ['Beta', 'Alpha'])
  expect(groups.map((g) => [g.key, g.rows.map((r) => r.id), g.callable])).toEqual([
    ['Beta', ['a', 'b'], 2],
    ['Kelvin', ['c'], 0],
  ])
  expect(otherModels(rows[0] as AccountRow, 'beta')).toBe(1)
  expect(otherModels(rows[2] as AccountRow, 'KELVIN')).toBe(0)
  expect(groupAccounts(rows.slice().reverse(), ['Beta', 'Alpha']).map((g) => g.rows.length)).toEqual([2, 1])
})

test('a model named like an unnamed group is a group of its own, apart from the accounts without models', () => {
  const rows = [mk({ id: 'n', models: ['none'], auto_models: false }), mk({ id: 'm', models: [], auto_models: false, discovery: null }), mk({ id: 'u', models: ['undiscovered'], auto_models: false })]
  for (const order of [rows, rows.slice().reverse()]) {
    const groups = groupAccounts(order, [])
    expect(new Set(groups.map((g) => g.id)).size).toBe(3)
    expect(groups.map((g) => [g.kind, g.key, g.rows.map((r) => r.id)]).sort()).toEqual([
      ['model', 'none', ['n']],
      ['model', 'undiscovered', ['u']],
      ['none', 'none', ['m']],
    ])
  }
})

test('a preset that has no metering shows no reading at all; windows and balances are both shown', () => {
  const quota = { windows: [{ name: '5h', used_percent: 40, span_seconds: 18_000, resets_at: null }], balances: [{ currency: 'CNY', total: '7.50', granted: '0', topped_up: '7.50' }], observed_at: '2026-12-17T08:00:00Z' }
  const html = (metering?: Parameters<typeof MeterCell>[0]['metering']) => renderToStaticMarkup(createElement(MeterCell, { account: { state: 'normal', quota: quota as AccountRow['quota'] }, metering }))
  for (const kind of [undefined, 'quota', 'balance', 'unknown'] as const) {
    expect(html(kind), String(kind)).toContain('40%')
    expect(html(kind), String(kind)).toContain('CNY 7.50')
  }
  expect(html('none')).not.toMatch(/40%|CNY/)
  expect(html('none')).toContain('nometer')
})

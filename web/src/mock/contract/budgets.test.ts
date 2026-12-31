import { expect, test } from 'vitest'
import { modelFits } from '../../data/views/budgets'
import { createWorld } from './world'

const lin = (script: Parameters<typeof createWorld>[0] = {}) => createWorld({ me: 'usr_lin', pricing: 'on', budgets: 'on', ...script })
const ids = (rules: readonly { id: string }[]) => rules.map((r) => r.id)

test('the samples hold every shape a budget page has to show', async () => {
  const { rules, token_weights, unpriced_models, count_log } = await lin().budgets()
  const by = (id: string) => rules.find((r) => r.id === id)
  expect(ids(rules).slice(0, 5)).toEqual(['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek', 'bud_evalnone'])
  expect(by('all-month')).toMatchObject({ origin: 'config', created_at: null, cycle_start: '2026-11-30T16:00:00.000Z', cycle_end: '2026-12-31T16:00:00.000Z' })
  expect(by('bud_betaweek')).toMatchObject({ cycle_start: '2026-12-13T16:00:00.000Z', cycle_end: '2026-12-20T16:00:00.000Z', cap_reached: false, unpriced_attempts: 3 })
  expect(by('bud_betaglms')).toMatchObject({ matched_models: ['glm-5.3'], uncovered_aliases: ['claude-sonnet-5-5'] })
  expect(by('bud_evalnone')).toMatchObject({ matched_models: [], matched_model_count: 0 })
  expect(by('bud_linday00')).toMatchObject({ username: 'lin', cap_reached: true, enforce: true })
  expect(by('bud_linwatch')).toMatchObject({ cap_reached: true, enforce: false, would_reject_calls: 17 })
  expect(by('bud_mineold0')).toMatchObject({ managed_by: 'member', target_missing: true, cycle_end: null })
  expect(token_weights).not.toEqual({ input: '1', output: '5', cache_read: '0.1', cache_write: '1.25', cache_write_1h: '2' })
  expect(unpriced_models).toEqual([])
  expect(count_log.failing_since).toBeNull()
})

test('each script changes only what it names', async () => {
  expect((await lin({ budgets: 'empty' }).budgets()).rules).toEqual([])
  expect((await lin({ budgets: 'backfilling' }).budgets()).rules.some((r) => r.backfilling)).toBe(true)
  expect((await lin({ budgets: 'log_failing' }).budgets()).count_log.failing_since).not.toBeNull()
  for (const [script, problem] of [[{ budgets: 'currency_changed' }, 'currency_changed'], [{ pricing: 'off' }, 'pricing_unavailable']] as const) {
    for (const r of (await lin(script).budgets()).rules) expect(r.problem, r.id).toBe(r.metric === 'list_cost' ? problem : null)
  }
  expect((await lin({ pricing: 'unpriced' }).budgets()).unpriced_models.map((m) => m.model)).toEqual(['MiniMax-M3', 'qwen3-coder-plus'])
  const off = createWorld({ budgets: 'off', ledger: false })
  expect((await off.capabilities()).features).toMatchObject({ budgets: false, ledger: false, events: false })
  for (const read of [off.budgets(), off.myBudgets()]) await expect(read).rejects.toEqual({ code: 'budgets_unavailable', status: 503 })
  await expect(off.myCalls({})).rejects.toEqual({ code: 'ledger_unavailable', status: 503 })
})

test('a member sees the shared totals and the rules on them, and nothing an administrator keeps back', async () => {
  const mine = await lin().myBudgets()
  expect(ids(mine.shared)).toEqual(['all-month', 'bud_alltoken', 'bud_betaglms', 'bud_betaweek'])
  expect(ids(mine.own)).toEqual(['bud_linday00', 'bud_linregex', 'bud_linwatch', 'bud_keyadmin', 'bud_mineci00', 'bud_minemain', 'bud_mineold0'])
  expect(mine.own.find((r) => r.id === 'bud_linregex')).toMatchObject({ model_pattern: null, matched_models: ['claude-sonnet-5-5'], editable: false, note: null })
  expect(mine.shared.find((r) => r.id === 'bud_betaweek')).toMatchObject({ used: 30_300_000, cap: 33_300_000, editable: false })
  expect(JSON.stringify(mine)).not.toMatch(/count_log|unpriced_models|uncovered_aliases|username|user_id|re:|只限高价模型|usr_wei|key_adm_ops|gpt-/)
})

test('a reset starts the count again, and a new rule counts what the cycle already holds', async () => {
  const world = lin()
  expect(await world.resetMyBudget({ id: 'bud_minemain' })).toMatchObject({ used: 0, estimated: 0, counted_since: '2026-12-17T08:00:00.000Z' })
  expect(await world.createMyBudget({ key_id: 'key_lin_main', metric: 'requests', cap: 0, cycle: 'day' })).toMatchObject({ managed_by: 'member', editable: true, enforce: true, note: '', cap_reached: true, backfilling: true })
  for (let i = 0; i < 8; i++) await world.updateMyBudget({ id: 'bud_minemain', cap: i })
  await expect(world.updateMyBudget({ id: 'bud_minemain', cap: 9 })).rejects.toEqual({ code: 'rate_limited', status: 429 })
})

test.each([
  [null, ['glm-5.3', 'a/b'], []],
  [' GLM-5.3 ', ['glm-5.3'], ['glm-5.3-air']],
  ['glm-*', ['GLM-5.3', 'glm-a/b'], ['my-glm-5.3']],
  ['glm-5.*', ['glm-5.3'], ['glm-5-3']],
  ['re:claude-(opus|sonnet)-.*', ['Claude-Opus-9'], ['x-claude-opus-9']],
] as const)('%s covers whole names in any letter case', (pattern, inside, outside) => {
  const fits = modelFits(pattern)
  expect(inside.filter((m) => fits?.(m))).toEqual(inside)
  expect(outside.filter((m) => fits?.(m))).toEqual([])
})

test.each(['re:', 're:(', 're:a)|(?:b', 're:(?i)glm', 're:(?=a)b', 're:(a)\\1'])('%s is left to the gateway to judge', (pattern) => {
  expect(modelFits(pattern)).toBeNull()
})

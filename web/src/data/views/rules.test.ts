import { expect, test } from 'vitest'
import { CONFIG } from '../../mock/contract/samples'
import { accountsSnippet, configDuration, listsNaming, patienceOf, projectRules, projectsUsing } from './rules'

const p = (o: Partial<(typeof CONFIG)['projects'][number]>) => ({ name: 'alpha', origin: 'config' as const, policy: null, deadline: null, models: null, max_concurrency: null, queue_limit: null, queue_wait_s: null, accounts: null, ...o })

test.each([['6h0m0s', '6h'], ['1m30s', '1m30s'], ['0s', '0s'], ['2h0m5s', '2h5s'], ['1.5s', '1.5s'], ['soon', 'soon']])('the Go duration %s is written %s', (go, written) => {
  expect(configDuration(go)).toBe(written)
})

test('only the fields a project wrote get a snippet; the rest are null or unwritten', () => {
  const r = projectRules('alpha', { ...CONFIG, projects: [p({ max_concurrency: 4, queue_wait_s: 0 })] })
  expect(r.listed).toBe(true)
  expect([r.accounts, r.models, r.deadline]).toEqual([null, null, { written: false }])
  expect(r.concurrency).toEqual({ max: 4, limit: null, waitS: 0, snippet: 'max_concurrency: 4\nqueue_wait: 0', exempt: [], allExempt: false })
  expect(r.policy).toEqual({ written: false, modes: ['online', 'standard'] })
})

test('an unwritten mode lists the own default of each listed model, standard for one the models section leaves out, names compared as the gateway does', () => {
  const config = { ...CONFIG, models: [...CONFIG.models, { model: 'strase-model', strategy: null, fallback: [], policy: 'experiment', policies: null }] }
  const modes = (models: string[] | null) => projectRules('alpha', { ...config, projects: [p({ models })] }).policy
  expect(modes(['DEEPSEEK-V4-PRO', ' Stra\u017fe-Model'])).toEqual({ written: false, modes: ['experiment', 'online'] })
  expect(modes(['deepseek-v4-pro', 'not-in-section'])).toEqual({ written: false, modes: ['online', 'standard'] })
  expect(modes(['not-in-section'])).toEqual({ written: false, modes: ['standard'] })
  expect(modes(null)).toEqual({ written: false, modes: ['experiment', 'online', 'standard'] })
  expect(projectRules('alpha', { ...CONFIG, models: CONFIG.models.slice(2), projects: [p({})] }).policy).toEqual({ written: false, modes: ['online', 'standard'] })
})

test.each([
  ['an empty table', {}, { full: 'end', stallMs: 300_000, coolMs: null }],
  ['online as built in', { round_wait_max: '8s', stall: '5m0s', on_full: 'end' }, { full: 'end', stallMs: 300_000, coolMs: 8000 }],
  ['experiment as built in', { round_wait_max: 'stall', stall: '30m0s', on_full: 'wait' }, { full: 'wait', stallMs: 1_800_000, coolMs: 1_800_000 }],
  ['a round wait past the stall window', { round_wait_max: '2m0s', stall: '45s', on_full: 'wait' }, { full: 'wait', stallMs: 45_000, coolMs: 45_000 }],
  ['stall with no stall window', { round_wait_max: 'stall' }, { full: 'end', stallMs: 300_000, coolMs: 300_000 }],
] as const)('the patience of %s', (_, fields, want) => {
  expect(patienceOf({ ...CONFIG.policies[0]!.table, round_wait_max: null, stall: null, on_full: null, ...fields })).toEqual(want)
  expect(patienceOf(undefined)).toEqual({ full: 'end', stallMs: 300_000, coolMs: null })
})

test('a written mode a model does not allow refuses the calls to that model, unless the project lists its models', () => {
  const refused = (o: Partial<(typeof CONFIG)['projects'][number]>) => projectRules('alpha', { ...CONFIG, projects: [p(o)] }).policy
  expect(refused({ policy: 'standard' })).toMatchObject({ written: true, refused: ['deepseek-v4-pro'] })
  expect(refused({ policy: 'online' })).toMatchObject({ written: true, refused: [] })
  expect(refused({ policy: 'standard', models: ['glm-5.3'] })).toMatchObject({ written: true, refused: [] })
})

test('the queue caps do not hold the modes that wait when full: all of them, some, or none when no cap is written', () => {
  const policies = CONFIG.policies.map((x) => (x.name === 'experiment' ? { ...x, table: { ...x.table, on_full: 'wait' as const } } : x))
  const exempt = (o: Partial<(typeof CONFIG)['projects'][number]>) => projectRules('alpha', { ...CONFIG, policies, projects: [p({ max_concurrency: 8, ...o })] }).concurrency
  expect(exempt({ policy: 'experiment', queue_limit: 20, queue_wait_s: 30 })).toMatchObject({ exempt: ['experiment'], allExempt: true })
  expect(exempt({ models: ['glm-5.3', 'deepseek-v4-pro'], queue_wait_s: 30 })).toMatchObject({ exempt: ['standard'], allExempt: false })
  expect(exempt({ policy: 'online', queue_limit: 20 })).toMatchObject({ exempt: [], allExempt: false })
  expect(exempt({ policy: 'experiment', queue_limit: 0 })).toMatchObject({ exempt: [], allExempt: false })
})

test('calls with their own upstream key are noted only when a key of the project may bring one and there is a list or a cap', () => {
  const keys = [{ id: 'k', projects: ['alpha'], byok: true, no_project: null, source: 'static-keys', origin: 'config' as const }]
  const byok = (o: Partial<(typeof CONFIG)['projects'][number]>, gateway = true) => projectRules('alpha', { ...CONFIG, byok: gateway, keys, projects: [p(o)] }).byokExempt
  expect([byok({ accounts: ['a'] }), byok({ max_concurrency: 4 }), byok({}), byok({ max_concurrency: 0 }), byok({ accounts: ['a'] }, false)]).toEqual([true, true, false, false, false])
})

test('a project the configuration does not name is unlisted with every field unwritten', () => {
  const r = projectRules('nobody', CONFIG)
  expect([r.listed, r.accounts, r.concurrency.snippet, r.policy.written, r.deadline.written]).toEqual([false, null, null, false, false])
})

test('the keys of a project are the ones that list it; only keys of static-keys get a snippet, three at most', () => {
  const keys = ['k1', 'k2', 'k3', 'k4'].map((id) => ({ id, projects: ['alpha'], byok: false, no_project: null, source: 'static-keys', origin: 'config' as const })).concat([{ id: 'other', projects: ['alpha'], byok: false, no_project: null, source: 'ldap', origin: 'config' as const }])
  const r = projectRules('alpha', { ...CONFIG, keys })
  expect(r.keys).toMatchObject({ kind: 'listed', ids: ['k1', 'k2', 'k3', 'k4', 'other'] })
  const at = (id: string) => [`# plugins › static-keys › config › keys › ${id}`, 'projects: [alpha]']
  expect(r.keys.kind === 'listed' ? r.keys.snippet?.split('\n') : null).toEqual([...at('k1'), ...at('k2'), ...at('k3'), '# +1'])
  const wrapped = projectRules('alpha', { ...CONFIG, keys: [{ ...keys[0], id: 'k\nprojects: [x]' }] })
  expect(wrapped.keys.kind === 'listed' ? wrapped.keys.snippet?.split('\n') : null).toEqual(['# plugins › static-keys › config › keys › k projects: [x]', 'projects: [alpha]'])
})

test('the card foot, the cell foot and the next step read the configuration as written', () => {
  const projects = [p({ name: 'a', policy: 'experiment', accounts: ['x'] }), p({ name: 'b', accounts: ['y', 'x'] }), p({ name: 'c', policy: 'experiment' })]
  expect(projectsUsing('experiment', projects)).toEqual(['a', 'c'])
  expect(listsNaming('x', projects)).toEqual(['a', 'b'])
  expect(listsNaming('X', projects)).toEqual([])
  expect(accountsSnippet(['x'])).toBe('projects:\n  my-project:\n    accounts: [x]')
})

test('names YAML would read as something else are quoted in every snippet, plain names are not', () => {
  const odd = ['glm-5.3', 'model@v2', 'a,b', 'ns:model', 'yes', 'Null', '123', 'two words', '-x']
  const quoted = '[glm-5.3, "model@v2", "a,b", "ns:model", "yes", "Null", "123", "two words", "-x"]'
  const r = projectRules('alpha', { ...CONFIG, projects: [p({ models: odd, accounts: ['123', 'acct_1'], policy: 'on' })] })
  expect([r.models?.snippet, r.accounts?.snippet, r.policy.written ? r.policy.snippet : null]).toEqual([`models: ${quoted}`, 'accounts: ["123", acct_1]', 'policy: "on"'])
  expect(accountsSnippet(['123', 'acct_1'], 'my@project')).toBe('projects:\n  "my@project":\n    accounts: ["123", acct_1]')
})

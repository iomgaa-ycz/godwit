import { describe, expect, test } from 'vitest'
import type { Discovery, PresetView, Reload } from '../contract'
import { PRESETS } from '../../mock/contract/samples'
import {
  blankText, check, codexPatch, codexStartBody, createBody, editState, entryOf, isLogin, NUMBER_FIELDS, parseModels, parseNames, parseTags, prefill, tagProblem, updateBody,
  type Entry, type FormText, type Secrets,
} from './form'
import { deleteProblem, DISCOVERY_WHY, INVALID_PHRASES, locateInvalid, reloadReport, saveProblem, testProblem, testView } from './formWords'

const preset = (id: string): PresetView => PRESETS.find((p) => p.id === id) as PresetView
const GLM: Entry = { kind: 'preset', preset: preset('glm-coding') }
const CODEX: Entry = { kind: 'preset', preset: preset('codex') }
const OPENAI: Entry = { kind: 'custom', adapter: 'openai-compat' }
const KEY = { credential: 'TEST-ONLY-key', proxy: '' }
const NONE: Secrets = { credential: '', proxy: '', proxyTouched: false }

const text = (over: Partial<FormText> = {}): FormText => ({ ...blankText(GLM, 'a1'), ...over })

describe('entries', () => {
  test('a preset, the two custom endpoints, and an unknown id', () => {
    expect(entryOf('glm-coding', PRESETS)).toEqual(GLM)
    expect(entryOf('custom-openai', PRESETS)).toEqual(OPENAI)
    expect(entryOf('custom-anthropic', PRESETS)).toEqual({ kind: 'custom', adapter: 'anthropic' })
    expect(entryOf('nope', PRESETS)).toBeUndefined()
    expect(isLogin(CODEX)).toBe(true)
    expect(isLogin(GLM)).toBe(false)
  })
})

describe('the body of a new account', () => {
  test('a preset sends its id, the key and the suggested models, and no settings of its own', () => {
    const body = createBody(GLM, text(), KEY)
    expect(body).toEqual({ account: 'a1', preset: 'glm-coding', definition: { credential: 'TEST-ONLY-key', models: ['glm-5.3'] } })
    expect('adapter' in body.definition).toBe(false)
  })

  test('without models there is no models key, and never a null or an empty list', () => {
    const body = createBody(GLM, text({ models: '  ' }), KEY)
    expect('models' in body.definition).toBe(false)
    expect(JSON.stringify(body)).not.toMatch(/"models"|null|queue_wait_s|queue_wait_seconds/)
  })

  test('a custom endpoint names its adapter and sends no preset', () => {
    const body = createBody(OPENAI, { ...blankText(OPENAI, 'c1'), baseUrl: 'http://127.0.0.1:8000/v1' }, KEY)
    expect(body).toEqual({ account: 'c1', definition: { adapter: 'openai-compat', credential: 'TEST-ONLY-key', settings: { base_url: 'http://127.0.0.1:8000/v1' } } })
    expect('preset' in body).toBe(false)
  })

  test('a changed address is the only setting sent, and the preset address itself is not', () => {
    expect(createBody(GLM, text({ baseUrl: 'https://proxy.example/v1' }), KEY).definition.settings).toEqual({ base_url: 'https://proxy.example/v1' })
    expect('settings' in createBody(GLM, text(), KEY).definition).toBe(false)
  })

  test('models keep their alias, the switches and limits go as typed, the proxy only when set', () => {
    const t = text({ models: 'glm-5.3, up=caller', autoModels: 'false', excludeModels: 'x, y', maxConcurrency: '4', weight: '2', firstEventWait: '30' })
    const d = createBody(GLM, t, { credential: 'TEST-ONLY-key', proxy: ' http://127.0.0.1:7890 ' }).definition
    expect(d).toMatchObject({ models: ['glm-5.3', { name: 'up', alias: 'caller' }], auto_models: false, exclude_models: ['x', 'y'], max_concurrency: 4, weight: 2, first_event_wait: 30, proxy: 'http://127.0.0.1:7890' })
    expect('auto_models' in createBody(GLM, text(), KEY).definition).toBe(false)
  })

  test('a login preset never carries a credential', () => {
    expect('credential' in createBody(CODEX, blankText(CODEX, 'x1'), KEY).definition).toBe(false)
  })
})

describe('the patch of an edit', () => {
  const file = { adapter: 'openai-compat', models: ['glm-5.3', { name: 'up', alias: 'caller' }], settings: { base_url: 'https://a.example/v1', plan: 'glm-coding' }, first_event_wait: 45, event_gap_wait: 20, max_concurrency: 4, auto_models: true }
  const base = prefill('a1', file)

  test('the form is filled from the file only, aliases and all', () => {
    expect(base).toMatchObject({ models: 'glm-5.3, up=caller', baseUrl: 'https://a.example/v1', firstEventWait: '45', eventGapWait: '20', maxConcurrency: '4', autoModels: 'true' })
  })

  test('nothing changed is an empty patch, with no key, no proxy and no settings', () => {
    expect(updateBody('a1', base, { ...base }, NONE, true)).toEqual({ account: 'a1', patch: {} })
  })

  test('the models are sent whole, with the alias kept, only when they changed; a cleared box is null', () => {
    expect(updateBody('a1', base, { ...base, models: 'glm-5.3, up=caller, more' }, NONE, false).patch.models).toEqual(['glm-5.3', { name: 'up', alias: 'caller' }, 'more'])
    expect(updateBody('a1', base, { ...base, models: 'glm-5.3,   up=caller' }, NONE, false).patch).toEqual({})
    expect(updateBody('a1', base, { ...base, models: '' }, NONE, false).patch).toEqual({ models: null })
  })

  test('clearing one watchdog sends null for it and nothing for the other', () => {
    expect(updateBody('a1', base, { ...base, firstEventWait: '' }, NONE, false).patch).toEqual({ first_event_wait: null })
    expect(updateBody('a1', base, { ...base, eventGapWait: '90', maxConcurrency: '' }, NONE, false).patch).toEqual({ event_gap_wait: 90, max_concurrency: null })
  })

  test('only the changed setting is sent, and the auto switch is never nulled', () => {
    expect(updateBody('a1', base, { ...base, baseUrl: 'https://b.example/v1' }, NONE, false).patch).toEqual({ settings: { base_url: 'https://b.example/v1' } })
    expect(updateBody('a1', base, { ...base, autoModels: 'false' }, NONE, false).patch).toEqual({ auto_models: false })
    expect(updateBody('a1', { ...base, autoModels: '' }, { ...base, autoModels: '' }, NONE, false).patch).toEqual({})
  })

  test('the key and the proxy travel only when the person changed them', () => {
    expect(updateBody('a1', base, { ...base }, { credential: 'TEST-ONLY-new', proxy: '', proxyTouched: false }, true).patch).toEqual({ credential: 'TEST-ONLY-new' })
    expect(updateBody('a1', base, { ...base }, { credential: '', proxy: 'http://p.example:1', proxyTouched: true }, false).patch).toEqual({ proxy: 'http://p.example:1' })
    expect(updateBody('a1', base, { ...base }, { credential: '', proxy: '', proxyTouched: true }, true).patch).toEqual({ proxy: null })
    expect(updateBody('a1', base, { ...base }, { credential: '', proxy: '', proxyTouched: true }, false).patch).toEqual({})
  })

  test('the runtime figures of a row are not what the form is filled from', () => {
    const row = { id: 'a1', models: ['served-only'], configured_models: ['served-only'], file_status: 'current', file }
    expect(editState(row as never)).toMatchObject({ editable: true, text: { models: 'glm-5.3, up=caller' } })
  })
})

describe('source tags', () => {
  const file = { adapter: 'openai-compat', source_tags: ['cn', 'shared'] }
  const base = prefill('a1', file)
  const asked = (over: Partial<FormText>, tagDraft?: string) => check({ create: false, entry: null, text: { ...base, ...over }, base, credential: '', taken: [], tagDraft }).sourceTags

  test('a new account sends its tags, once each, and no key without any', () => {
    expect(createBody(GLM, text({ sourceTags: 'cn vip-1 cn' }), KEY).definition.source_tags).toEqual(['cn', 'vip-1'])
    expect('source_tags' in createBody(GLM, text(), KEY).definition).toBe(false)
  })

  test('an edit is filled from the file and sends the whole list only when the set of tags changed; none left is an empty list', () => {
    expect(parseTags(base.sourceTags)).toEqual(['cn', 'shared'])
    expect(parseTags(prefill('a1', { adapter: 'x', source_tags: null }).sourceTags)).toEqual([])
    expect(updateBody('a1', base, { ...base, maxConcurrency: '2' }, NONE, false).patch).toEqual({ max_concurrency: 2 })
    expect(updateBody('a1', base, { ...base, sourceTags: 'shared cn' }, NONE, false).patch).toEqual({})
    expect(updateBody('a1', base, { ...base, sourceTags: 'cn shared vip' }, NONE, false).patch).toEqual({ source_tags: ['cn', 'shared', 'vip'] })
    expect(updateBody('a1', base, { ...base, sourceTags: '' }, NONE, false).patch).toEqual({ source_tags: [] })
  })

  test('the device login does not take them, so they wait for the patch after it', () => {
    const t = { ...blankText(CODEX, 'x1'), sourceTags: 'codex' }
    expect('source_tags' in codexStartBody(CODEX, t)).toBe(false)
    expect(codexPatch(t)).toEqual({ source_tags: ['codex'] })
    expect(codexPatch(blankText(CODEX, 'x1'))).toBeNull()
  })

  test.each<[string, ReturnType<typeof tagProblem>]>([
    ['vip', null],
    ['0-a_b', null],
    ['a'.repeat(64), null],
    ['a'.repeat(65), 'tagBad'],
    ['', 'tagBad'],
    ['VIP', 'tagBad'],
    ['-a', 'tagBad'],
    ['a b', 'tagBad'],
    ['标签', 'tagBad'],
    ['cn', 'tagTaken'],
  ])('%j beside cn: %s', (tag, want) => expect(tagProblem(tag, ['cn'])).toBe(want))

  test('what stands in the box unadded holds the save back', () => {
    expect(asked({})).toBeUndefined()
    expect(asked({}, '  ')).toBeUndefined()
    expect(asked({}, 'vip')).toBe('tagPending')
    expect(asked({}, 'cn')).toBe('tagTaken')
    expect(asked({}, 'VIP')).toBe('tagBad')
  })
})

describe('the state of the file', () => {
  const file = { adapter: 'openai-compat', models: ['m'] }
  test('current and changed are editable, changed says so', () => {
    expect(editState({ id: 'a', file, file_status: 'current' })).toMatchObject({ editable: true, changed: false })
    expect(editState({ id: 'a', file, file_status: 'changed' })).toMatchObject({ editable: true, changed: true })
  })
  test('missing, invalid and unreadable are not editable, and no old text is carried', () => {
    for (const reason of ['missing', 'invalid', 'unreadable'] as const) {
      expect(editState({ id: 'a', file: reason === 'missing' ? null : file, file_status: reason })).toEqual({ editable: false, reason })
    }
    expect(editState({ id: 'a', file: null, file_status: 'current' })).toEqual({ editable: false, reason: 'unreadable' })
  })
})

describe('the checks before sending', () => {
  const args = (over: Partial<Parameters<typeof check>[0]> = {}) => ({ create: true, entry: GLM, text: text(), base: text(), credential: 'TEST-ONLY-key', taken: [] as string[], ...over })

  test('an account name follows the rule, and a taken one is refused', () => {
    expect(check(args())).toEqual({})
    for (const id of ['', '.hidden', 'a b', '中', 'a/b']) expect(check(args({ text: text({ id }) })).id).toBe('idBad')
    for (const id of ['a', '_x', '-x', 'A.b-c_d', 'new']) expect(check(args({ text: text({ id }) })).id).toBeUndefined()
    expect(check(args({ taken: ['a1'] })).id).toBe('idTaken')
  })

  test('a new key account needs a key, a login does not', () => {
    expect(check(args({ credential: '  ' })).credential).toBe('keyRequired')
    expect(check(args({ entry: CODEX, text: blankText(CODEX, 'x1'), credential: '' })).credential).toBeUndefined()
    expect(check(args({ create: false, credential: '' })).credential).toBeUndefined()
  })

  test('an address is https or http, a loopback http one is fine, a custom one is required', () => {
    expect(check(args({ text: text({ baseUrl: 'http://127.0.0.1:8080/v1' }) })).baseUrl).toBeUndefined()
    for (const baseUrl of ['ftp://x.example', 'no scheme', 'https://']) expect(check(args({ text: text({ baseUrl }) })).baseUrl).toBe('urlBad')
    expect(check(args({ entry: OPENAI, text: blankText(OPENAI, 'c1') })).baseUrl).toBe('urlRequired')
    expect(check(args({ create: false, text: text({ baseUrl: '' }) })).baseUrl).toBe('urlRequired')
  })

  test('the watchdogs are whole seconds from 1 to 3600, the weight from 0 to 1000, the rest whole numbers', () => {
    const bad = (over: Partial<FormText>) => check(args({ text: text(over) }))
    expect(bad({ firstEventWait: '1', eventGapWait: '3600' })).toEqual({})
    expect(bad({ firstEventWait: '0' }).firstEventWait).toBe('watchdog')
    expect(bad({ eventGapWait: '3601' }).eventGapWait).toBe('watchdog')
    expect(bad({ firstEventWait: '1.5' }).firstEventWait).toBe('int')
    expect(bad({ weight: '1001' }).weight).toBe('weight')
    expect(bad({ maxRpm: '-1' }).maxRpm).toBe('int')
    expect(bad({ priority: '-3' }).priority).toBeUndefined()
    expect(bad({ queueWait: 'x' }).queueWait).toBe('int')
    expect(bad({ models: 'a=' }).models).toBe('pair')
    expect(NUMBER_FIELDS.map((n) => n.key)).toEqual(['max_concurrency', 'queue_limit', 'queue_wait', 'max_rpm', 'weight', 'priority', 'first_event_wait', 'event_gap_wait'])
  })
})

describe('invalid account phrases', () => {
  const FIELD: Record<string, string> = {
    'account: invalid': 'id',
    'adapter: required': 'adapter',
    'models: required': 'models',
    'auto_models: unsupported by adapter': 'models',
    'exclude_models: requires auto_models': 'exclude',
    'exclude_models: invalid': 'exclude',
    'credential: forbidden for template': 'credential',
    'credential: invalid seed': 'credential',
    'auto_models: forbidden for template': 'advanced',
    'exclude_models: forbidden for template': 'advanced',
    'first_event_wait: invalid': 'firstEventWait',
    'event_gap_wait: invalid': 'eventGapWait',
    'source_tags: invalid': 'sourceTags',
    'source_tags: forbidden for template': 'sourceTags',
    'proxy: invalid': 'proxy',
    'settings: invalid': 'settings',
    'settings: rejected by adapter': 'settings',
    'definition: invalid': 'form',
  }

  test('all eighteen phrases land on their field, each with words of its own', () => {
    expect(Object.keys(INVALID_PHRASES).sort()).toEqual(Object.keys(FIELD).sort())
    const keys = new Set<string>()
    for (const [phrase, field] of Object.entries(FIELD)) {
      const at = locateInvalid(phrase)
      expect(at.field).toBe(field)
      keys.add(at.key)
      expect(saveProblem('create', { code: 'invalid_account', status: 400, message: phrase })).toMatchObject({ field, words: at.key, cls: 'N', check: false })
    }
    expect(keys.size).toBe(18)
  })

  test('a phrase outside the table, or none, is the form\'s own problem and is never carried along', () => {
    for (const message of ['models[2]: unknown field "x"', undefined, '__proto__', 'constructor']) {
      const p = saveProblem('update', { code: 'invalid_account', status: 400, ...(message === undefined ? {} : { message }) })
      expect(p).toMatchObject({ field: 'form', words: 'invalidOther' })
      expect(JSON.stringify(p)).not.toContain('unknown field')
    }
  })
})

describe('what a failed save says', () => {
  const f = (code: string, status: number) => ({ code, status })

  test('the three other 400 codes', () => {
    expect(saveProblem('create', f('unknown_preset', 400))).toMatchObject({ words: 'unknownPreset', cls: 'N' })
    expect(saveProblem('create', f('adapter_unavailable', 400))).toMatchObject({ words: 'adapterUnavailable', cls: 'N' })
    expect(saveProblem('update', f('bad_request', 400))).toMatchObject({ words: 'badRequest', cls: 'N' })
  })

  test('a name already taken goes back to the name; a changed file is told apart in create and update', () => {
    expect(saveProblem('create', f('account_exists', 409))).toMatchObject({ words: 'exists', field: 'id', cls: 'N' })
    expect(saveProblem('create', f('account_changed', 409))).toMatchObject({ words: 'changedCreate', field: 'id', cls: 'N', check: true })
    expect(saveProblem('update', f('account_changed', 409))).toMatchObject({ words: 'changedUpdate', reload: true, cls: 'N' })
    expect(saveProblem('update', f('account_not_found', 404))).toMatchObject({ words: 'gone', gone: true })
  })

  test('a refusal or a server failure needs a check; an answer that never came, or a reload that did not finish, is unknown', () => {
    for (const code of ['account_refused', 'account_write_failed', 'internal_error']) expect(saveProblem('create', f(code, code === 'account_refused' ? 409 : 500))).toMatchObject({ words: 'unconfirmed', cls: 'V', check: true })
    for (const [code, status, words] of [['reload_unavailable', 503, 'unknown'], ['reload_timeout', 504, 'unknown'], ['network_error', 0, 'noAnswer'], ['bad_answer', 200, 'noAnswer']] as const) {
      expect(saveProblem('update', f(code, status))).toMatchObject({ words, cls: 'U', check: true })
    }
    expect(saveProblem('create', f('banned', 403))).toMatchObject({ words: 'generic', check: false })
  })

  test('a delete is certain only when the account was not there', () => {
    expect(deleteProblem(f('account_not_found', 404))).toEqual({ words: 'gone', check: false, gone: true })
    for (const [code, status] of [['account_changed', 409], ['account_refused', 409], ['internal_error', 500], ['reload_unavailable', 503], ['reload_timeout', 504], ['network_error', 0], ['bad_answer', 200]] as const) {
      expect(deleteProblem(f(code, status))).toEqual({ words: 'deleteCheck', check: true, gone: false })
    }
  })
})

describe('what a reload says besides the saved account', () => {
  test('nothing to list when it is empty or all applied', () => {
    expect(reloadReport({ results: [], watch_errors: [] })).toEqual({ items: [], watchErrors: [] })
    expect(reloadReport({ results: [{ source: 'godwit.yaml', result: 'applied', reason: null }], watch_errors: [] })).toEqual({ items: [], watchErrors: [] })
  })
  test('other sources that did not apply keep their reason and line, and every watcher error keeps its text', () => {
    const r: Reload = {
      results: [
        { source: 'accounts/x.json', result: 'invalid', reason: 'unknown field (line 7)' },
        { source: 'accounts/y.json', result: 'refused', reason: null },
        { source: 'accounts/z.json', result: 'skipped', reason: null },
        { source: 'godwit.yaml', result: 'applied', reason: null },
      ],
      watch_errors: ['watch one', 'watch two'],
    }
    const report = reloadReport(r)
    expect(report.items.map((i) => [i.source, i.result, i.reason?.key ?? null, i.reason?.line ?? null])).toEqual([
      ['accounts/x.json', 'invalid', 'unknownField', 7],
      ['accounts/y.json', 'refused', null, null],
      ['accounts/z.json', 'skipped', null, null],
    ])
    expect(report.watchErrors).toEqual(['watch one', 'watch two'])
  })
})

describe('the connection test', () => {
  const disc = (over: Partial<Discovery>): Discovery => ({ models: null, fetched_at: null, attempted_at: null, last_error: null, last_error_status: null, ...over })

  test('success counts the models', () => {
    expect(testView({ account: 'a', result: 'succeeded', discovery: disc({ models: ['m1', 'm2'] }) })).toEqual({ k: 'ok', count: 2 })
  })

  test('each of the eight failure categories has its own words, and http_status carries the code', () => {
    const seen = new Set<string>()
    for (const last_error of DISCOVERY_WHY) {
      const v = testView({ account: 'a', result: 'failed', discovery: disc({ last_error, last_error_status: last_error === 'http_status' ? 401 : null }) })
      expect(v).toMatchObject({ k: 'failed', why: last_error, status: last_error === 'http_status' ? 401 : null })
      if (v.k === 'failed') seen.add(v.why)
    }
    expect(seen.size).toBe(8)
    expect(testView({ account: 'a', result: 'failed', discovery: disc({ last_error: null }) })).toMatchObject({ why: 'other' })
  })

  test('a failure leaves the good list the gateway kept, and says how long it is', () => {
    expect(testView({ account: 'a', result: 'failed', discovery: disc({ models: ['keep'], last_error: 'timeout' }) })).toMatchObject({ kept: 1 })
    expect(testView({ account: 'a', result: 'failed', discovery: disc({ last_error: 'timeout' }) })).toMatchObject({ kept: null })
  })

  test('the gateway\'s refusals are told apart; anything else is unknown', () => {
    for (const [code, words] of [['template_account', 'template'], ['discovery_unsupported', 'unsupported'], ['discovery_in_progress', 'inProgress'], ['generation_changed', 'generationChanged'], ['discovery_unavailable', 'unavailable']] as const) {
      expect(testProblem({ code, status: 400 })).toEqual({ k: 'refused', words })
    }
    expect(testProblem({ code: 'internal_error', status: 500 })).toEqual({ k: 'unknown' })
    expect(testProblem({ code: 'network_error', status: 0 })).toEqual({ k: 'unknown' })
  })

  test('a refusal at the door (a ban, or a read held by one) is told as a refusal, never as an unknown result', () => {
    expect(testProblem({ code: 'banned', status: 403 })).toEqual({ k: 'refused', words: 'unavailable' })
    expect(testProblem({ code: 'banned', status: 403, held: true })).toEqual({ k: 'refused', words: 'unavailable' })
  })
})

describe('the Codex login', () => {
  test('the start body names the account as `account`, carries models as typed, and no null or limit', () => {
    const t = { ...blankText(CODEX, 'x1'), models: 'gpt-5.5-codex, up=caller', autoModels: 'true' as const, excludeModels: 'old', maxConcurrency: '3', firstEventWait: '30' }
    const body = codexStartBody(CODEX, t)
    expect(body).toEqual({ account: 'x1', models: ['gpt-5.5-codex', { name: 'up', alias: 'caller' }], auto_models: true, exclude_models: ['old'] })
    expect('id' in body).toBe(false)
    expect(JSON.stringify(body)).not.toMatch(/null|proxy|max_concurrency|first_event_wait/)
  })

  test('with nothing set, the body is only the account', () => {
    expect(codexStartBody(CODEX, { ...blankText(CODEX, 'x1'), models: '' })).toEqual({ account: 'x1' })
  })

  test('the patch holds only the limits the person set, and is null when none', () => {
    expect(codexPatch({ ...blankText(CODEX, 'x1'), maxConcurrency: '3', priority: '-1', firstEventWait: '30' })).toEqual({ max_concurrency: 3, priority: -1, first_event_wait: 30 })
    expect(codexPatch(blankText(CODEX, 'x1'))).toBeNull()
  })
})

test('models parse to strings or pairs, without repeats', () => {
  expect(parseModels('a, b,，a  c=d')).toEqual(['a', 'b', { name: 'c', alias: 'd' }])
})

describe('models round-trip through the box', () => {
  const file = (models: unknown[]) => ({ adapter: 'openai-compat', models }) as unknown as Parameters<typeof prefill>[1]
  const items = [{ name: 'vendor/model v2', alias: 'main' }, 'plain', 'a=b', { name: 'x=y', alias: 'p=q' }, 'one, two', 'with"quote', '"starts', { name: 'n', alias: 'a b' }]

  test('every item of a file comes back as it was', () => {
    expect(parseModels(prefill('a1', file(items)).models)).toEqual(items)
  })

  test('what is typed with no quotes reads as before', () => {
    expect(parseModels('a=b=c, "d e"=f , "g h"  i=')).toEqual([{ name: 'a', alias: 'b=c' }, { name: 'd e', alias: 'f' }, 'g h', { name: 'i', alias: '' }])
    expect(parseModels('"broken, x')).toEqual(['"broken', 'x'])
  })

  test('a change of the list sends the items that were there unchanged, and no change sends none', () => {
    const base = prefill('a1', file(items))
    expect(updateBody('a1', base, base, { credential: '', proxy: '', proxyTouched: false }, false).patch).toEqual({})
    const more = { ...base, models: `${base.models}, new` }
    expect(updateBody('a1', base, more, { credential: '', proxy: '', proxyTouched: false }, false).patch).toEqual({ models: [...items, 'new'] })
  })
})

describe('excluded names round-trip through the box', () => {
  const file = (names: unknown[]) => ({ adapter: 'openai-compat', exclude_models: names }) as unknown as Parameters<typeof prefill>[1]
  const names = ['vendor/model v2', 're:^a{1,3}$', 'plain', 'a=b', '"starts', 'with"quote']

  test('every name of a file comes back as it was, and typed plain names read as before', () => {
    expect(parseNames(prefill('a1', file(names)).excludeModels)).toEqual(names)
    expect(parseNames('a, b,，a  c=d "e f"')).toEqual(['a', 'b', 'c=d', 'e f'])
    expect(parseNames('"broken, x')).toEqual(['"broken', 'x'])
  })

  test('adding one name sends the others whole, and no change sends none', () => {
    const base = prefill('a1', file(names))
    expect(updateBody('a1', base, base, NONE, false).patch).toEqual({})
    expect(updateBody('a1', base, { ...base, excludeModels: `${base.excludeModels}, other` }, NONE, false).patch).toEqual({ exclude_models: [...names, 'other'] })
  })
})

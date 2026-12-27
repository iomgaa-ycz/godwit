// @vitest-environment node
import { afterEach, describe, expect, test, vi } from 'vitest'
import { CONFIG, PLUGINS, PRESETS } from '../mock/contract/samples'
import { createWorld } from '../mock/contract/world'
import { badAnswer, expectShape, readAccountDetail, readCallsStats, readFileSettings, readPreset, readPresets, type Spec } from './contract'
import { routes } from './http'

const world = createWorld()
const accountRows = await world.accounts()
const detail = await world.account(accountRows.accounts[0].id)
const stats = await world.callsStats({ period: 'last:24h' })
const status = await world.status()

type Json = Record<string, unknown>
const BAD = { code: 'bad_answer', status: 200 }

function answerWith(body: unknown): void {
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify(body), { status: 200 }))
}
afterEach(() => vi.unstubAllGlobals())

/** `value` with the dotted `path` removed, or replaced when `to` is given. */
function changed<T>(value: T, path: string, to?: unknown): Json {
  const copy = structuredClone(value) as Json
  const keys = path.split('.')
  let at: Json = copy
  for (const k of keys.slice(0, -1)) at = at[k] as Json
  const last = keys[keys.length - 1]
  if (arguments.length >= 3) at[last] = to
  else delete at[last]
  return copy
}

interface Case {
  name: string
  good: unknown
  call: () => Promise<unknown>
  bad: [string, unknown][]
}

const CASES: Case[] = [
  {
    name: 'status',
    good: status,
    call: () => routes.status(),
    bad: [
      ['no version', changed(status, 'version')],
      ['in_flight as text', changed(status, 'in_flight', '1')],
      ['no accounts block', changed(status, 'accounts')],
      ['no callable count', changed(status, 'accounts.callable')],
      ['needs_person not a list', changed(status, 'accounts.needs_person', 'b')],
      ['last_reload missing', changed(status, 'last_reload')],
      ['an array instead of an object', []],
    ],
  },
  {
    name: 'config',
    good: CONFIG,
    call: () => routes.config(),
    bad: [
      ['no records', changed(CONFIG, 'records')],
      ['keys_listed as text', changed(CONFIG, 'keys_listed', 'yes')],
      ['models not a list', changed(CONFIG, 'models', {})],
      ['no policies', changed(CONFIG, 'policies')],
      ['null instead of an object', null],
    ],
  },
  {
    name: 'plugins',
    good: PLUGINS,
    call: () => routes.plugins(),
    bad: [
      ['no slots', changed(PLUGINS, 'slots')],
      ['slots null', changed(PLUGINS, 'slots', null)],
      ['a string', 'slots'],
    ],
  },
  {
    name: 'accounts',
    good: accountRows,
    call: () => routes.accounts(),
    bad: [
      ['no snapshot_at', changed(accountRows, 'snapshot_at')],
      ['no discovery_storage', changed(accountRows, 'discovery_storage')],
      ['accounts an object', changed(accountRows, 'accounts', {})],
    ],
  },
  {
    name: 'account detail',
    good: detail,
    call: () => routes.account(detail.id),
    bad: [
      ['no state', changed(detail, 'state')],
      ['no file_status', changed(detail, 'file_status')],
      ['id as number', changed(detail, 'id', 7)],
      ['a file that is not an object', changed(detail, 'file', 'adapter: x')],
      ['a file without an adapter', changed(detail, 'file', { settings: {} })],
      ['a file whose adapter is not text', changed(detail, 'file', { adapter: 1 })],
      ['a file whose settings is a list', changed(detail, 'file', { adapter: 'x', settings: [] })],
      ['a file whose settings is text', changed(detail, 'file', { adapter: 'x', settings: 'k: v' })],
    ],
  },
  {
    name: 'presets',
    good: { presets: PRESETS },
    call: () => routes.presets(),
    bad: [
      ['presets not a list', { presets: {} }],
      ['no presets key', {}],
      ['a preset whose settings is a list', { presets: [{ ...PRESETS[0], settings: [] }] }],
      ['a preset whose settings is null', { presets: [{ ...PRESETS[0], settings: null }] }],
    ],
  },
  {
    name: 'calls_stats',
    good: stats,
    call: () => routes.callsStats({ period: 'last:24h' }),
    bad: [
      ['total without waits', changed(stats, 'total.waits')],
      ['waits null', changed(stats, 'total.waits', null)],
      ['waits a list', changed(stats, 'total.waits', [])],
      ['no total', changed(stats, 'total')],
      ['no buckets', changed(stats, 'buckets')],
      ['bucket_ms as text', changed(stats, 'bucket_ms', '1')],
    ],
  },
]

describe.each(CASES)('$name', ({ good, call, bad }) => {
  test('a compliant answer is read as it is', async () => {
    answerWith(good)
    await expect(call()).resolves.toEqual(good)
  })

  test.each(bad)('a non-compliant answer (%s) is a bad answer', async (_name, body) => {
    answerWith(body)
    await expect(call()).rejects.toEqual(BAD)
  })
})

describe('the view conversions', () => {
  test('an account whose file is absent or null reads as no file', () => {
    expect(readAccountDetail({ ...detail, file: null }).file).toBeNull()
  })

  test('an account file keeps every key it has, and its settings are read as written', () => {
    const file = { adapter: 'openai-compat', credential: 'k', settings: { base_url: 'u' } }
    expect(readAccountDetail({ ...detail, file: file as never }).file).toEqual(file)
    expect(readAccountDetail({ ...detail, file: { adapter: 'x', settings: null } as never }).file).toEqual({ adapter: 'x', settings: null })
    expect(() => readAccountDetail({ ...detail, file: { adapter: 'x', settings: 'k' } as never })).toThrow(expect.objectContaining(BAD))
  })

  test('the state of a file\'s settings key: absent, null or an object', () => {
    expect(readFileSettings({})).toBeUndefined()
    expect(readFileSettings({ settings: undefined })).toBeUndefined()
    expect(readFileSettings({ settings: null })).toBeNull()
    expect(readFileSettings({ settings: { a: 1 } as never })).toEqual({ a: 1 })
    expect(() => readFileSettings({ settings: [] as never })).toThrow(expect.objectContaining(BAD))
  })

  test('a preset keeps its fields and an object for its settings; a list does not pass', () => {
    expect(readPreset(PRESETS[0] as never)).toEqual(PRESETS[0])
    expect(() => readPreset({ ...PRESETS[0], settings: [] } as never)).toThrow(expect.objectContaining(BAD))
    expect(readPresets({ presets: PRESETS } as never)).toEqual({ presets: PRESETS })
    expect(() => readPresets({ presets: null } as never)).toThrow(expect.objectContaining(BAD))
  })

  test('calls_stats reads total.waits as an object and keeps the rest of the answer', () => {
    expect(readCallsStats(stats as never)).toEqual(stats)
    expect(() => readCallsStats(changed(stats, 'total.waits') as never)).toThrow(expect.objectContaining(BAD))
    expect(() => readCallsStats({ ...stats, total: undefined } as never)).toThrow(expect.objectContaining(BAD))
  })

  test('badAnswer carries the status of the answer it rejects, 200 by default', () => {
    expect(badAnswer()).toEqual(BAD)
    expect(badAnswer(204)).toEqual({ code: 'bad_answer', status: 204 })
  })
})

describe('expectShape', () => {
  const SPEC: Spec = { s: 'string', n: 'number', b: 'boolean', a: 'array', o: 'object', ns: 'nullable-string', no: 'nullable-object', na: 'nullable-array', nn: 'nullable-number', inner: { x: 'string' } }
  const OK = { s: '', n: 0, b: false, a: [], o: {}, ns: null, no: null, na: null, nn: null, inner: { x: 'v' } }

  test('an answer with every key of the right kind passes unchanged, extra keys included', () => {
    expect(expectShape(OK, SPEC)).toBe(OK)
    const more = { ...OK, extra: 1 }
    expect(expectShape(more, SPEC)).toBe(more)
  })

  test('a nullable kind accepts null and its own kind, not another', () => {
    const own = { ...OK, ns: 's', no: {}, na: [], nn: 1 }
    expect(expectShape(own, SPEC)).toBe(own)
    for (const [key, wrong] of [['ns', 1], ['no', []], ['na', {}], ['nn', '1']] as const) expect(() => expectShape({ ...OK, [key]: wrong }, SPEC), key).toThrow(expect.objectContaining(BAD))
  })

  test('a missing key, a wrong kind, an array where an object belongs and a missing nested key are all bad', () => {
    for (const key of Object.keys(SPEC)) {
      const without: Json = { ...OK }
      delete without[key]
      expect(() => expectShape(without, SPEC), key).toThrow(expect.objectContaining(BAD))
    }
    expect(() => expectShape({ ...OK, o: [] }, SPEC)).toThrow(expect.objectContaining(BAD))
    expect(() => expectShape({ ...OK, a: {} }, SPEC)).toThrow(expect.objectContaining(BAD))
    expect(() => expectShape({ ...OK, inner: {} }, SPEC)).toThrow(expect.objectContaining(BAD))
    expect(() => expectShape({ ...OK, inner: null }, SPEC)).toThrow(expect.objectContaining(BAD))
    for (const top of [null, [], 'x', 1, undefined]) expect(() => expectShape(top, SPEC)).toThrow(expect.objectContaining(BAD))
  })
})

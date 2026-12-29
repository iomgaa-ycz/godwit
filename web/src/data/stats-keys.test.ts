import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, test } from 'vitest'
import { rebuildStats, STATS_KEY_TABLE } from './contract'

/**
 * The export keeps only the keys of its key table; this file ties that table to the contract text, so a key the contract
 * gains (or loses) cannot pass unseen into (or silently out of) an export. The contract is read by indentation: the
 * first-level keys of the `properties:` of a schema, following the `$ref`s of its `allOf`.
 */
type Schemas = Map<string, string[]>

function readSchemas(text: string): Schemas {
  const schemas: Schemas = new Map()
  const lines = text.split('\n')
  const start = lines.findIndex((l) => l === '  schemas:')
  let name = ''
  for (const line of lines.slice(start + 1)) {
    if (/^\S/.test(line) || /^ {2}\S/.test(line)) break
    const head = /^ {4}([A-Za-z0-9_]+):\s*$/.exec(line)
    if (head) {
      name = head[1] as string
      schemas.set(name, [])
      continue
    }
    if (name) (schemas.get(name) as string[]).push(line)
  }
  return schemas
}

interface Line {
  indent: number
  text: string
}

const REF = /\$ref:\s*["']?#\/components\/schemas\/([A-Za-z0-9_]+)["']?/
const KEY = /^["']?([A-Za-z0-9_]+)["']?:/

/**
 * The keys a schema's own `properties:` lists, at its top level or inside an `allOf` item, following the `$ref`s of the
 * items; the properties of a property are not its keys. A shape this reader does not know (`oneOf`, a `properties:` kept
 * in flow style, a bare `-` item) is an error, never a silent skip.
 */
function keysOf(schemas: Schemas, name: string, seen = new Set<string>()): string[] {
  if (seen.has(name)) return []
  seen.add(name)
  const raw = schemas.get(name)
  if (!raw) throw new Error(`schema ${name} is not in the contract`)
  const lines: Line[] = raw.filter((l) => l.trim() !== '').map((l) => ({ indent: l.length - l.trimStart().length, text: l.trim() }))
  const top = Math.min(...lines.map((l) => l.indent))
  const keys: string[] = []
  let allOf = -1
  let dash = -1
  lines.forEach(({ indent, text }, i) => {
    if (indent === top && !text.startsWith('-')) {
      if (/^(oneOf|anyOf):/.test(text)) throw new Error(`${name}: ${text.split(':')[0]} is not read by this test`)
      allOf = text.startsWith('allOf:') ? indent : -1
      dash = -1
    }
    const inAllOf = allOf >= 0 && indent >= allOf && !(indent === allOf && !text.startsWith('-'))
    if (inAllOf && text.startsWith('-')) {
      if (text === '-') throw new Error(`${name}: an allOf item that starts on its own line is not read by this test`)
      dash = indent
      const ref = REF.exec(text)
      if (ref) keys.push(...keysOf(schemas, ref[1] as string, seen))
    }
    const own = indent === top || (dash >= 0 && inAllOf && indent === dash + 2)
    const props = /^(- )?properties:\s*(.*)$/.exec(text)
    if (!props || !own) return
    if (props[1] || (props[2] !== '' && !(props[2] as string).startsWith('#'))) throw new Error(`${name}: properties written as "${text}" is not read by this test`)
    const first = lines[i + 1]
    if (!first || first.indent <= indent) throw new Error(`${name}: properties has no keys`)
    for (const next of lines.slice(i + 1)) {
      if (next.indent <= indent) break
      const key = next.indent === first.indent ? KEY.exec(next.text) : null
      if (key) keys.push(key[1] as string)
    }
  })
  return [...new Set(keys)]
}

const contract = (): Schemas => readSchemas(readFileSync(join(process.cwd(), '..', 'api/admin/openapi.yaml'), 'utf8'))
const sorted = (keys: readonly string[]): string[] => [...keys].sort()

describe('the key reader (counter-examples)', () => {
  const read = (body: string[]): Schemas => readSchemas(['components:', '  schemas:', ...body].join('\n'))

  test('it lists the first-level keys only', () => {
    const schemas = read([
      '    Inner:',
      '      type: object',
      '      properties:',
      '        a: {type: integer}',
      '        deep:',
      '          type: object',
      '          properties:',
      '            hidden: {type: integer}',
    ])
    expect(keysOf(schemas, 'Inner')).toEqual(['a', 'deep'])
  })

  test.each([
    ['dashes level with allOf, single-quoted flow ref', ['      allOf:', "      - {$ref: '#/components/schemas/Inner'}", '      - type: object', '        properties:', '          k: {type: string}']],
    ['dashes indented, double-quoted block ref', ['      allOf:', '        - $ref: "#/components/schemas/Inner"', '        - type: object', '          properties:', '            k: {type: string}']],
    ['spaced flow ref, unquoted ref, quoted key, comment after properties', ['      allOf:', "        - { $ref: '#/components/schemas/Inner' }", '        - type: object', '          properties:  # own keys', "            'k': {type: string}"]],
  ])('it reads an allOf item whatever its spelling: %s', (_style, tail) => {
    const schemas = read(['    Inner:', '      properties:', '        a: {type: integer}', '    Joined:', ...tail])
    expect(sorted(keysOf(schemas, 'Joined'))).toEqual(['a', 'k'])
  })

  test('the properties of a property are not keys of the schema', () => {
    const schemas = read(['    Joined:', '      allOf:', '      - type: object', '        properties:', '          m:', '            properties:', '              nested: {type: string}'])
    expect(keysOf(schemas, 'Joined')).toEqual(['m'])
  })

  test.each([
    ['oneOf', ['    X:', '      oneOf:', "      - {$ref: '#/components/schemas/Y'}"]],
    ['properties in flow style', ['    X:', '      properties: {a: {type: string}}']],
    ['an allOf item on its own line', ['    X:', '      allOf:', '      -', "        $ref: '#/components/schemas/Y'"]],
  ])('a shape it does not read is an error, not an empty answer: %s', (_what, body) => {
    expect(() => keysOf(read([...body, '    Y:', '      properties:', '        a: {type: string}']), 'X')).toThrow()
  })
})

describe('the key table of an export against the contract', () => {
  const schemas = contract()
  const LEVELS: [string, readonly string[], string][] = [
    ['answer', STATS_KEY_TABLE.answer, 'CallsStatsAnswer'],
    ['window', STATS_KEY_TABLE.window, 'CallsWindow'],
    ['segments', STATS_KEY_TABLE.segments, 'StatsSegments'],
    ['wait', STATS_KEY_TABLE.wait, 'StatsWait'],
    ['usage value', STATS_KEY_TABLE.usage, 'StatsUsageValue'],
    ['bucket', STATS_KEY_TABLE.bucket, 'StatsBucket'],
    ['metrics', STATS_KEY_TABLE.metrics, 'StatsMetrics'],
  ]

  test.each(LEVELS)('%s lists exactly the properties of its schema', (_level, table, schema) => {
    expect(sorted(table)).toEqual(sorted(keysOf(schemas, schema)))
  })

  test('the total has the keys of the metrics and nothing else; a group adds its key and buckets', () => {
    expect(sorted(keysOf(schemas, 'StatsTotal'))).toEqual(sorted(STATS_KEY_TABLE.metrics))
    expect(sorted(keysOf(schemas, 'StatsGroup'))).toEqual(sorted([...STATS_KEY_TABLE.metrics, 'key', 'buckets']))
  })
})

/** An answer that carries every key of the table at every level, each value marked by where it sits. */
function full(): Record<string, unknown> {
  const mark = (path: string, keys: readonly string[]): Record<string, unknown> => Object.fromEntries(keys.map((k) => [k, `${path}.${k}`]))
  const segments = mark('seg', STATS_KEY_TABLE.segments)
  const bucket = { ...mark('bucket', STATS_KEY_TABLE.bucket), segments }
  const metrics = {
    ...mark('m', STATS_KEY_TABLE.metrics),
    segments,
    outcomes: { success: 1, refused: 2 },
    codes: { retry_exhausted: 1 },
    blocked_by_category: { transient: 1 },
    usage: { tokens: mark('usage', STATS_KEY_TABLE.usage) },
    waits: { admission: mark('wait', STATS_KEY_TABLE.wait) },
  }
  return {
    ...mark('answer', STATS_KEY_TABLE.answer),
    window: mark('window', STATS_KEY_TABLE.window),
    total: metrics,
    groups: [{ ...metrics, key: 'k', buckets: [bucket] }],
    buckets: [bucket],
  }
}

describe('a key the table does not list never gets through, at any level', () => {
  test('an answer that has only listed keys is kept whole', () => {
    expect(rebuildStats(full())).toEqual(full())
  })

  const withExtra = (edit: (a: any) => any): Record<string, unknown> => {
    const answer = full()
    edit(answer)
    return answer
  }
  const LEAKS: [string, (a: any) => any][] = [
    ['the answer', (a) => (a.leak = 'x')],
    ['the window', (a) => (a.window.leak = 'x')],
    ['the total', (a) => (a.total.leak = 'x')],
    ['the segments of the total', (a) => (a.total.segments.leak = 'x')],
    ['an item of the usage of the total', (a) => (a.total.usage.tokens.leak = 'x')],
    ['a stage of the waits of the total', (a) => (a.total.waits.admission.leak = 'x')],
    ['a group', (a) => (a.groups[0].leak = 'x')],
    ['the usage of a group', (a) => (a.groups[0].usage.tokens.leak = 'x')],
    ['a stage of the waits of a group', (a) => (a.groups[0].waits.admission.leak = 'x')],
    ['the segments of a group', (a) => (a.groups[0].segments.leak = 'x')],
    ['a bucket of a group', (a) => (a.groups[0].buckets[0].leak = 'x')],
    ['the segments of a bucket of a group', (a) => (a.groups[0].buckets[0].segments.leak = 'x')],
    ['a bucket of the answer', (a) => (a.buckets[0].leak = 'x')],
    ['the segments of a bucket of the answer', (a) => (a.buckets[0].segments.leak = 'x')],
  ]

  test.each(LEAKS)('an extra key on %s is dropped', (_where, edit) => {
    expect(rebuildStats(withExtra(edit))).toEqual(full())
  })

  test('the keys that the data names (outcomes, codes, wait stages, usage items) stay', () => {
    const kept = rebuildStats(full()) as any
    expect(Object.keys(kept.total.outcomes)).toEqual(['success', 'refused'])
    expect(Object.keys(kept.total.codes)).toEqual(['retry_exhausted'])
    expect(Object.keys(kept.total.waits)).toEqual(['admission'])
    expect(Object.keys(kept.total.usage)).toEqual(['tokens'])
  })
})

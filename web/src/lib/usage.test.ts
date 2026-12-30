import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, test } from 'vitest'
import { fmtTokens } from './format'
import { TOKEN_MEASURES, usageView, type UsageMap } from './usage'

const m = (value: number, source = 'measured', unit: string | null = 'token') => ({ value, unit, source })

const CACHED: UsageMap = { input_tokens: m(2368), output_tokens: m(634), cache_read_tokens: m(6144), cache_write_tokens: m(0, 'unavailable') }

describe('the token measures of a call', () => {
  test('the prompt is the input with what the cache read and wrote, and the total adds the output', () => {
    const v = usageView({ ...CACHED, cache_write_tokens: m(100) })
    expect(v.prompt).toEqual({ value: 8612, estimated: false })
    expect(v.output).toEqual({ value: 634, estimated: false })
    expect(v.total).toEqual({ value: 9246, estimated: false, partial: false })
    expect(v.others).toEqual([])
  })

  test('a measure the upstream did not report is unknown, not zero, and leaves the prompt known', () => {
    const v = usageView(CACHED)
    expect(v.cacheWrite).toBeNull()
    expect(v.prompt?.value).toBe(8512)
    expect(v.total).toEqual({ value: 9146, estimated: false, partial: false })
  })

  test('a measured zero stays a zero', () => {
    const v = usageView({ input_tokens: m(591), output_tokens: m(0), cache_read_tokens: m(0, 'unavailable'), cache_write_tokens: m(0, 'unavailable') })
    expect(v.output).toEqual({ value: 0, estimated: false })
    expect(v.total).toEqual({ value: 591, estimated: false, partial: false })
  })

  test('an unknown output leaves a partial total of what is known', () => {
    const v = usageView({ ...CACHED, output_tokens: m(0, 'unavailable') })
    expect(v.output).toBeNull()
    expect(v.total).toEqual({ value: 8512, estimated: false, partial: true })
  })

  test('without the input there is no prompt, even when the cache is known', () => {
    const v = usageView({ cache_read_tokens: m(1024) })
    expect(v.prompt).toBeNull()
    expect(v.cacheRead?.value).toBe(1024)
    expect(v.total).toEqual({ value: 1024, estimated: false, partial: true })
  })

  test('what the cache read and wrote is one sum of what is known, and unknown while neither is', () => {
    expect(usageView({ cache_read_tokens: m(0), cache_write_tokens: m(500) }).cache).toEqual({ value: 500, estimated: false })
    expect(usageView(CACHED).cache).toEqual({ value: 6144, estimated: false })
    expect(usageView({ input_tokens: m(5), cache_read_tokens: m(0, 'unavailable') }).cache).toBeNull()
  })

  test('one estimated part makes the sums it is in estimates, and only those', () => {
    const v = usageView({ ...CACHED, output_tokens: m(700, 'estimated') })
    expect(v.prompt?.estimated).toBe(false)
    expect(v.output?.estimated).toBe(true)
    expect(v.total?.estimated).toBe(true)
  })

  test.each([
    ['an empty map', {}],
    ['every measure unreported', { input_tokens: m(0, 'unavailable'), output_tokens: m(0, 'unavailable') }],
    ['a value that is not a number', { input_tokens: m(Number.NaN) }],
  ])('%s says nothing', (_what, usage) => {
    const v = usageView(usage)
    expect(v.total).toBeNull()
    expect(v.prompt).toBeNull()
    expect(v.others).toEqual([])
  })
})

describe('what the cache wrote for an hour', () => {
  test('it is a part of the cache write: in no sum, and not among the measures the console does not know', () => {
    const v = usageView({ ...CACHED, cache_write_tokens: m(1000), cache_write_1h_tokens: m(256) })
    expect(v.cacheWrite1h).toEqual({ value: 256, estimated: false })
    expect(v).toEqual({ ...usageView({ ...CACHED, cache_write_tokens: m(1000) }), cacheWrite1h: { value: 256, estimated: false } })
  })

  test('unreported it is unknown', () => {
    expect(usageView(CACHED).cacheWrite1h).toBeNull()
    expect(usageView({ ...CACHED, cache_write_1h_tokens: m(0, 'unavailable') }).cacheWrite1h).toBeNull()
  })
})

describe('measures the console does not know', () => {
  test('they are listed by name with their unit and never join the tokens, not even one counted in tokens', () => {
    const v = usageView({ ...CACHED, reasoning_tokens: m(400), audio_seconds: m(12.5, 'estimated', 'second'), images: m(0, 'unavailable', 'count') })
    expect(v.total?.value).toBe(9146)
    expect(v.others).toEqual([
      { name: 'audio_seconds', value: 12.5, unit: 'second', estimated: true },
      { name: 'reasoning_tokens', value: 400, unit: 'token', estimated: false },
    ])
  })

  test('one whose unit the gateway could not settle keeps no unit', () => {
    expect(usageView({ credits: m(3, 'measured', null) }).others).toEqual([{ name: 'credits', value: 3, unit: null, estimated: false }])
  })
})

test('the four names are the ones the gateway writes', () => {
  const source = readFileSync(join(process.cwd(), '..', 'plugins/kind/chat/chat.go'), 'utf8')
  for (const name of Object.values(TOKEN_MEASURES)) expect(source, name).toContain(`"${name}"`)
})

describe('a token count in short', () => {
  test.each([
    [0, '0', '0'],
    [591, '591', '591'],
    [8512, '8,512', '8,512'],
    [12_400, '1.2 万', '12.4K'],
    [124_000, '12.4 万', '124K'],
    [33_090_000, '3,309 万', '33.1M'],
    [555_000_000, '5.55 亿', '555M'],
  ])('%d', (n, zh, en) => {
    expect(fmtTokens(n, 'zh-CN')).toBe(zh)
    expect(fmtTokens(n, 'en')).toBe(en)
  })

  test('in a table cell the unit sits against the figure', () => {
    expect(fmtTokens(124_000, 'zh-CN', true)).toBe('12.4万')
    expect(fmtTokens(8512, 'zh-CN', true)).toBe('8,512')
    expect(fmtTokens(124_000, 'en', true)).toBe('124K')
  })
})

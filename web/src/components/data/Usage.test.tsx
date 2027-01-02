import '../../i18n'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactElement } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import { setLang } from '../../i18n'
import type { UsageMap } from '../../lib/usage'
import { UsageFlow, UsageKeyNum, UsagePair, UsageTotal } from './Usage'

const m = (value: number, source = 'measured') => ({ value, unit: 'token', source })
const shown = (el: ReactElement): string => {
  const text = render(el).container.textContent ?? ''
  cleanup()
  return text
}

afterEach(() => {
  cleanup()
  setLang('zh-CN')
  vi.unstubAllGlobals()
})

test.each([
  ['only written', { cache_read_tokens: m(0), cache_write_tokens: m(500) }, '缓存 500'],
  ['read and written', { cache_read_tokens: m(300), cache_write_tokens: m(500) }, '缓存 800'],
  ['one of the two unreported', { cache_read_tokens: m(300), cache_write_tokens: m(0, 'unavailable') }, '缓存 300'],
  ['one of the two an estimate', { cache_read_tokens: m(300, 'estimated'), cache_write_tokens: m(500) }, '缓存 ≈800'],
  ['a measured nothing', { cache_read_tokens: m(0), cache_write_tokens: m(0) }, '缓存 0'],
])('a call that reported nothing but its cache says all of it: %s', (_what, usage: UsageMap, text) => {
  expect(shown(<UsagePair usage={usage} />)).toBe(text)
})

test('a total that misses a side says "at least", an estimate says so, and one never hides the other', () => {
  const totals: [UsageMap, string, string][] = [
    [{ input_tokens: m(1_000), output_tokens: m(500) }, '1,500', '1,500'],
    [{ input_tokens: m(1_000), output_tokens: m(500, 'estimated') }, '≈1,500', '≈1,500'],
    [{ input_tokens: m(1_000), output_tokens: m(0, 'unavailable') }, '至少 1,000', 'at least 1,000'],
    [{ input_tokens: m(1_000, 'estimated') }, '至少 ≈1,000', 'at least ≈1,000'],
  ]
  for (const [usage, zh, en] of totals) {
    setLang('zh-CN')
    expect(shown(<UsageTotal usage={usage} />)).toBe(zh)
    setLang('en')
    expect(shown(<UsageTotal usage={usage} />)).toBe(en)
  }
})

test('a side nobody reported is a dash, a measured zero is a zero', () => {
  expect(shown(<UsagePair usage={{ input_tokens: m(1_000), output_tokens: m(0, 'unavailable') }} />)).toBe('1,000 → —')
  expect(shown(<UsagePair usage={{ input_tokens: m(1_000), output_tokens: m(0) }} />)).toBe('1,000 → 0')
  expect(shown(<UsagePair usage={{}} />)).toBe('—')
})

test('a Chinese magnitude keeps its space where there is room and gives it up on a narrow screen; an English one is part of the figure', () => {
  const usage = { input_tokens: m(21_000), output_tokens: m(1_926) }
  expect(shown(<UsagePair usage={usage} />)).toBe('2.1 万 → 1,926')
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  expect(shown(<UsagePair usage={usage} />)).toBe('2.1万 → 1,926')
  const many = { input_tokens: m(554_800_000), output_tokens: m(0) }
  const parts = (bare?: boolean) => {
    const key = render(<UsageKeyNum usage={many} bare={bare} />).container.querySelector('.num-key') as HTMLElement
    const said = [key.firstChild?.textContent, key.querySelector('.num-key__unit')?.textContent]
    cleanup()
    return said
  }
  expect([parts(), parts(true)]).toEqual([['5.55', ' 亿 token'], ['5.55', ' 亿']])
  setLang('en')
  expect(parts()).toEqual(['554.8M', ' tokens'])
  expect(parts(true)).toEqual(['554.8M', undefined])
})

test('the line under a key number is two pieces that break only in front of the arrow, so no figure parts from its unit', () => {
  const usage = { input_tokens: m(1_053_000_000, 'estimated'), output_tokens: m(63_660_000, 'estimated') }
  const line = () => {
    const figure = render(<UsageFlow usage={usage} />).container.querySelector('.ufig') as HTMLElement
    const said = [figure.textContent, ...[...figure.children].map((piece) => piece.textContent)]
    cleanup()
    return said
  }
  expect(line()).toEqual(['入 ≈10.53 亿 → 出 ≈6,366 万', '入 ≈10.53 亿', '→ 出 ≈6,366 万'])
  setLang('en')
  expect(line()).toEqual(['In ≈1.1B → Out ≈63.7M', 'In ≈1.1B', '→ Out ≈63.7M'])
})

test.each([
  ['the output', { input_tokens: m(5_000), output_tokens: m(0, 'unavailable') }, '至少，上游没报输出', 'At least, output unknown'],
  ['the input', { output_tokens: m(5_000) }, '至少，上游没报输入', 'At least, input unknown'],
  ['all but the cache', { cache_read_tokens: m(5_000) }, '至少，上游只报了缓存', 'At least, only cache known'],
])('a key number that misses %s stands alone, and the line under it says "at least" and what is missing', (_what, usage: UsageMap, zh, en) => {
  expect([shown(<UsageKeyNum usage={usage} />), shown(<UsageFlow usage={usage} />)]).toEqual(['5,000 token', zh])
  setLang('en')
  expect([shown(<UsageKeyNum usage={usage} />), shown(<UsageFlow usage={usage} />)]).toEqual(['5,000 tokens', en])
})

test('the card of a sum opens with its input and output in short, and has a line under the figures only for a mark that is on them', () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const card = (usage: UsageMap) => {
    render(<UsageTotal usage={usage} />)
    fireEvent.click(screen.getByRole('button'))
    const open = screen.getByRole('dialog')
    const said = [open.querySelector('.ulines__head')?.textContent, ...[...open.querySelectorAll('.ulines__note')].map((n) => n.textContent)]
    cleanup()
    return said
  }
  expect(card({ input_tokens: m(21_000), output_tokens: m(1_926) })).toEqual(['入 2.1 万 → 出 1,926'])
  expect(card({ input_tokens: m(21_000, 'estimated'), output_tokens: m(1_926) })).toEqual(['入 ≈2.1 万 → 出 1,926', '≈ 是估算的数。'])
  expect(card({ input_tokens: m(21_000) })).toEqual(['入 2.1 万 → 出 —', '上游没有报全，合计只含报了的。'])
})

test('a press on the figure holds every measure open, exact, with what the marks mean', () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  render(<UsagePair usage={{ input_tokens: m(21_034), cache_read_tokens: m(6_144), output_tokens: m(1_926, 'estimated'), cache_write_tokens: m(0, 'unavailable') }} />)
  fireEvent.click(screen.getByRole('button'))
  const card = screen.getByRole('dialog')
  expect([...card.querySelectorAll('.ulines__row')].map((r) => r.textContent)).toEqual(['输入（未命中缓存）21,034', '缓存读取6,144', '缓存写入—', '输出≈1,926', '合计≈29,104 token'])
  expect(card.textContent).toContain('≈ 是估算的数。')
})

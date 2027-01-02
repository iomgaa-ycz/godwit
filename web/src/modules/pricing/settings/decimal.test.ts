import { describe, expect, test } from 'vitest'
import { priceText, readPrice, readRate, readTokens, rescale, timesRate, type PerTokens } from './decimal'

const MOST = 1_000_000_000_000

describe('a price as written becomes whole micro-units without a floating-point step', () => {
  test.each([
    ['2', 'million', 2_000_000],
    ['14', 'million', 14_000_000],
    ['0', 'million', 0],
    ['0.000001', 'million', 1],
    ['1.234567', 'million', 1_234_567],
    ['0.1', 'million', 100_000],
    ['4.35', 'million', 4_350_000],
    ['1.1000000000', 'million', 1_100_000],
    [' 1,234.5 ', 'million', 1_234_500_000],
    ['1，234', 'million', 1_234_000_000],
    ['007', 'million', 7_000_000],
    ['5.', 'million', 5_000_000],
    ['1000000', 'million', MOST],
    ['0.002', 'thousand', 2_000_000],
    ['0.000000001', 'thousand', 1],
    ['1000', 'thousand', MOST],
  ] as const)('%j per %s tokens is %i', (text, per, micros) => {
    expect(readPrice(text, per)).toEqual({ value: micros, problem: null })
  })

  test.each([
    ['', 'million', 'empty'],
    ['  ', 'million', 'empty'],
    ['-1', 'million', 'bad'],
    ['+1', 'million', 'bad'],
    ['1e3', 'million', 'bad'],
    ['.5', 'million', 'bad'],
    ['1,5', 'million', 'bad'],
    ['1.2.3', 'million', 'bad'],
    ['¥2', 'million', 'bad'],
    ['NaN', 'million', 'bad'],
    ['0.0000001', 'million', 'places'],
    ['0.0000000001', 'thousand', 'places'],
    ['1000000.000001', 'million', 'large'],
    ['9'.repeat(400), 'million', 'large'],
  ] as const)('%j per %s tokens is refused as %s', (text, per, problem) => {
    expect(readPrice(text, per)).toEqual({ value: null, problem })
  })

  test('six decimals and every whole price from 1 to 100 come back as they were typed, in both units', () => {
    const micros = [0, 1, 9, 10, 999_999, 1_000_001, 123_456_789, 999_999_999_999, MOST, ...Array.from({ length: 100 }, (_, i) => (i + 1) * 1_000_000), ...Array.from({ length: 500 }, (_, i) => i * 7_919 + 1)]
    for (const per of ['million', 'thousand'] as PerTokens[]) for (const m of micros) expect(readPrice(priceText(m, per), per).value, `${m} per ${per}`).toBe(m)
    for (let n = 1; n <= 100; n++) expect(priceText(n * 1_000_000, 'million')).toBe(String(n))
    expect([priceText(1_234_567, 'million'), priceText(1_234_567, 'thousand'), priceText(MOST, 'million')]).toEqual(['1.234567', '0.001234567', '1000000'])
  })

  test('changing the unit moves the decimal point of what was typed, also when it is not a price yet', () => {
    expect([rescale('2', 'million', 'thousand'), rescale('0.002', 'thousand', 'million'), rescale('1,234.5', 'million', 'thousand')]).toEqual(['0.002', '2', '1.2345'])
    expect([rescale('0.1234567', 'million', 'thousand'), rescale('5000', 'thousand', 'million'), rescale('0', 'million', 'thousand')]).toEqual(['0.0001234567', '5000000', '0'])
    for (const text of ['', 'abc', '1,5', '-3']) expect(rescale(text, 'million', 'thousand')).toBe(text)
    expect(rescale('2.50', 'million', 'million')).toBe('2.50')
    for (const text of ['1.234567', '14', '0.000001', '999999.999999']) expect(rescale(rescale(text, 'million', 'thousand'), 'thousand', 'million')).toBe(text)
  })
})

test('a multiplier is a plain decimal from 0 to 1000 with at most three places, without trailing zeros', () => {
  expect(['0.80', '1', '0', '1000.000', '0.125', ' 2. '].map((t) => readRate(t).value)).toEqual(['0.8', '1', '0', '1000', '0.125', '2'])
  expect(['', '0.1234', '1000.001', '1001', '-1', '80%'].map((t) => readRate(t).problem)).toEqual(['empty', 'places', 'large', 'large', 'bad', 'bad'])
})

test('a tier starts at a whole number of tokens', () => {
  expect([readTokens('200,000').value, readTokens('200000').value, readTokens('0.5').problem, readTokens('200k').problem]).toEqual([200_000, 200_000, 'places', 'bad'])
})

test('a price in another currency is rounded half up from the written rates', () => {
  expect([timesRate(1_110_000, '6.66', '1'), timesRate(14_000_000, '1', '6.66'), timesRate(3, '0.5', '1'), timesRate(MOST, '0.123456789', '1')]).toEqual([7_392_600, 2_102_102, 2, 123_456_789_000])
  expect([timesRate(1, '1', '0'), timesRate(1, '1e3', '1')]).toEqual([null, null])
})

import { expect, test } from 'vitest'
import { spanText } from './words'

const MIN = 60_000
const SPANS = [1, 298, 4_180, 48_320, 59_970, 2 * MIN, 7 * MIN + 40_000, 60 * MIN, 125 * MIN]

test('a span on the page of a call is told in the unit it calls for, whole minutes in full, and never as a bare "2 分"', () => {
  expect(SPANS.map((ms) => spanText(ms, 'zh-CN'))).toEqual(['1 ms', '298 ms', '4.2 秒', '48.3 秒', '1 分钟', '2 分钟', '7 分 40 秒', '1 小时', '2 小时 5 分'])
})

test('in English the unit stands right at its figure', () => {
  expect(SPANS.map((ms) => spanText(ms, 'en'))).toEqual(['1ms', '298ms', '4.2s', '48.3s', '1m', '2m', '7m 40s', '1h', '2h 5m'])
})

import i18n from 'i18next'
import { expect, test } from 'vitest'
import '../i18n'
import { fmtBrief, fmtCountdown, fmtDay, fmtDayTime, fmtShare, fmtSpan, fmtWaitParts } from './format'

test('a share keeps two decimals under one percent and one above it', () => {
  expect([0.0003, 0.0044, 0.039, 0.923].map(fmtShare)).toEqual(['0.03%', '0.44%', '3.9%', '92.3%'])
})

test('only none and all read as 0% and 100%: one loss in 30,000 calls is not "0.00%"', () => {
  expect([0, 1].map(fmtShare)).toEqual(['0%', '100%'])
  expect([1 / 30_000, 299_999 / 300_000].map(fmtShare)).toEqual(['<0.01%', '>99.9%'])
})

test('a wait shorter than a tenth of a second says so, and only no wait at all is nothing', () => {
  expect([0, 1, 47, 99, 100, 260, 9_960].map((ms) => fmtWaitParts(ms, 'zh-CN'))).toEqual(['0 秒', '<0.1 秒', '<0.1 秒', '<0.1 秒', '0.1 秒', '0.3 秒', '10 秒'])
  expect(fmtWaitParts(47, 'en')).toBe('<0.1 s')
})

test('where tenths count, seconds keep one decimal up to the minute, and never show a sixtieth second', () => {
  const tenths = (ms: number) => fmtWaitParts(ms, 'zh-CN', { tenths: true })
  expect([4_180, 10_000, 31_204, 59_940, 59_960, 61_400].map(tenths)).toEqual(['4.2 秒', '10 秒', '31.2 秒', '59.9 秒', '1 分钟', '1 分 1 秒'])
  expect(fmtWaitParts(31_204, 'zh-CN')).toBe('31 秒')
})

test('what is left of a wait names its units, so that it never reads as a time of day', () => {
  const left = (lng: string) => [-1, 54_000, 59_600, 1_351_000, 4_320_000, 183_600_000].map((ms) => fmtCountdown(ms, i18n.getFixedT(lng)))
  expect(left('zh-CN')).toEqual(['0 秒', '54 秒', '1 分 0 秒', '22 分 31 秒', '1 小时 12 分', '2 天 3 小时'])
  expect(left('en')).toEqual(['0s', '54s', '1m 0s', '22m 31s', '1h 12m', '2d 3h'])
  expect(i18n.t('common.recoversIn', { left: left('zh-CN')[3] })).toBe('22 分 31 秒后恢复')
})

test('a length on a tag is one figure of two digits and a unit, and never sixty of one unit where the next one says it', () => {
  expect([1, 340, 999.6, 4_180, 9_960, 41_400, 59_700, 100_000, 226_400, 974_350, 59.8 * 60_000, 100 * 60_000, 12.4 * 3_600_000, 50 * 3_600_000].map(fmtBrief)).toEqual(['1ms', '340ms', '1s', '4.2s', '10s', '41s', '1m', '1.7m', '3.8m', '16m', '1h', '1.7h', '12h', '50h'])
})

test('a span names one day while it stays in it, both days once it crosses midnight, and a whole day by its date alone', () => {
  const at = (day: number, hour: number, minute = 0) => new Date(2026, 11, day, hour, minute).getTime()
  expect(fmtSpan(at(22, 8), at(22, 9), 'zh-CN')).toBe('12/22 周二 08:00–09:00')
  expect(fmtSpan(at(22, 23), at(23, 0), 'zh-CN')).toBe('12/22 周二 23:00–00:00')
  expect(fmtSpan(at(18, 8), at(19, 8), 'zh-CN')).toBe('12/18 周五 08:00 – 12/19 周六 08:00')
  expect(fmtSpan(at(18, 9, 28), at(19, 8), 'en')).toBe('Fri 12/18 09:28 – Sat 12/19 08:00')
  expect(fmtSpan(at(18, 0), at(19, 0), 'zh-CN')).toBe('12/18 周五')
})

test('a time always comes with its day: today by that word, the six days before it by their weekday, this weekday a week ago by its date', () => {
  const at = (day: number, hour: number, minute = 0, second = 0) => new Date(2026, 11, day, hour, minute, second).getTime()
  const now = at(25, 14, 30)
  const times = [at(25, 14, 2, 11), at(25, 0), at(24, 23, 59, 59), at(19, 0), at(18, 23, 40)]
  expect(times.map((t) => fmtDayTime(t, now, 'zh-CN'))).toEqual(['今天 14:02', '今天 00:00', '周四 23:59', '周六 00:00', '12-18 23:40'])
  expect(times.map((t) => fmtDayTime(t, now, 'en', true))).toEqual(['Today 14:02:11', 'Today 00:00:00', 'Thu 23:59:59', 'Sat 00:00:00', '12-18 23:40:00'])
  expect(times.map((t) => fmtDay(t, now, 'zh-CN', true))).toEqual(['今天', '今天', '周四', '周六', '12-18'])
  expect(times.map((t) => fmtDay(t, now, 'en', true)), 'inside a sentence').toEqual(['today', 'today', 'Thu', 'Sat', '12-18'])
})

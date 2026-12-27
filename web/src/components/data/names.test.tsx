import '../../i18n'
import { cleanup, render } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, beforeEach, expect, test } from 'vitest'
import { setClock } from '../../data/clock'
import { When, WhenRange } from './names'

const at = (day: number, hour: number, minute = 0, second = 0) => new Date(2026, 11, day, hour, minute, second).getTime()

beforeEach(() => setClock({ now: () => at(25, 14, 30), live: () => at(25, 14, 30) }))
afterEach(async () => {
  cleanup()
  await i18n.changeLanguage('zh-CN')
})

const said = (el: Parameters<typeof render>[0]) => render(el).container.textContent

test.each([
  ['zh-CN', ['今天 14:02:11', '周一 13:21:32'], ['今天 14:02 – 14:15', '周四 23:34 – 今天 00:15', '周三 05:34 – 07:48']],
  ['en', ['Today 14:02:11', 'Mon 13:21:32'], ['Today 14:02 – 14:15', 'Thu 23:34 – Today 00:15', 'Wed 05:34 – 07:48']],
])('%s: every time names its day, today too, and a span within one day names it once', async (lang, times, spans) => {
  await i18n.changeLanguage(lang)
  expect([at(25, 14, 2, 11), at(21, 13, 21, 32)].map((t) => said(<When t={t} seconds />))).toEqual(times)
  expect([[at(25, 14, 2), at(25, 14, 15)], [at(24, 23, 34), at(25, 0, 15)], [at(23, 5, 34), at(23, 7, 48)]].map(([from, to]) => said(<WhenRange from={from} to={to} />))).toEqual(spans)
})

test('inside an English sentence today is written small, at both ends of a span', async () => {
  await i18n.changeLanguage('en')
  expect(said(<When t={at(25, 2, 35)} inText />)).toBe('today 02:35')
  expect(said(<WhenRange from={at(25, 14, 2)} to={at(25, 14, 15)} inText />)).toBe('today 14:02 – 14:15')
  expect(said(<WhenRange from={at(24, 23, 34)} to={at(25, 0, 15)} inText />)).toBe('Thu 23:34 – today 00:15')
})

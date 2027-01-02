import '../../i18n'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import i18n from 'i18next'
import { expect, test } from 'vitest'
import { quotaLabel, quotaMark } from './QuotaMeter'

test.each([
  ['zh-CN', '5h', 18_000, '5 小时'],
  ['zh-CN', '5 hours', 18_000, '5 小时'],
  ['zh-CN', '7 days', 604_800, '7 天'],
  ['zh-CN', 'week', 604_800, '7 天'],
  ['zh-CN', 'balance', null, '余额'],
  ['zh-CN', 'interval', 0, '本期'],
  ['zh-CN', 'interval', 1_800, '30 分钟'],
  ['zh-CN', '5 hours', 19_800, '5 小时 30 分'],
  ['zh-CN', 'title', null, 'title'],
  ['zh-CN', 'unit 3 number 5', 0, 'unit 3 number 5'],
  ['en', 'interval', null, 'This period'],
  ['en', '7 days', 604_800, '7 d'],
])('in %s the window %s of %s seconds reads %s', (lng, name, span, label) => {
  expect(quotaLabel({ name, span_seconds: span }, i18n.getFixedT(lng))).toBe(label)
})

test.each([
  ['zh-CN', '5 hours', 18_000, '5h'],
  ['zh-CN', 'week', 604_800, '7d'],
  ['zh-CN', 'interval', 1_800, '30m'],
  ['zh-CN', '5 hours', 19_800, '5h30m'],
  ['zh-CN', 'interval', 45, '45s'],
  ['zh-CN', 'weekly', null, '7d'],
  ['zh-CN', 'interval', null, '本期'],
  ['zh-CN', 'unit 3 number 5', 0, '本期'],
  ['zh-CN', 'monthly', null, '每月'],
  ['en', 'interval', 0, 'This period'],
])('in %s the row of a table marks the window %s of %s seconds %s', (lng, name, span, mark) => {
  expect(quotaMark({ name, span_seconds: span }, i18n.getFixedT(lng))).toBe(mark)
})

test('a window label longer than the short ones widens its column for every line of the cell, so it never runs into the bar', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/data/data.css'), 'utf8')
  const rule = (sel: string) => css.match(new RegExp(`\\n${sel.replace('.', '\\.')} \\{([^}]*)\\}`))?.[1] ?? ''
  expect(rule('.qlines')).toMatch(/grid-template-columns: minmax\(20px, max-content\) minmax\(48px, 1fr\) 32px/)
  expect(rule('.qline')).toMatch(/display: contents/)
})

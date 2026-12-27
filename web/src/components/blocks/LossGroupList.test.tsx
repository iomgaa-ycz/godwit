import '../../i18n'
import { cleanup, render } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import i18n from 'i18next'
import { afterEach, expect, test, vi } from 'vitest'
import type { StatsGroup } from '../../data'
import { statsAnswer } from '../../mock/contract/calls'
import { en } from '../../i18n/en'
import { zhCN } from '../../i18n/zh-CN'
import { LossGroupList } from './LossGroupList'

afterEach(async () => {
  cleanup()
  await i18n.changeLanguage('zh-CN')
})

const sample = statsAnswer({ period: '7d', dimension: 'project' })
const group = (key: string | null, calls: number): StatsGroup => ({ ...(sample.total as unknown as StatsGroup), key, calls, buckets: [] })

const LANGS = [
  ['zh-CN', zhCN],
  ['en', en],
] as const

function lines(): string[] {
  return [...document.querySelectorAll('.lgroup')].map((el) => el.textContent ?? '')
}

test.each(LANGS)('%s: each known code reads in its own words and no code is shown', async (lang, words) => {
  await i18n.changeLanguage(lang)
  const groups = [group('retry_exhausted', 7), group('no_sources', 5), group('stalled', 3)]
  render(<LossGroupList groups={groups} linkOf={() => null} empty="none" />)
  const shown = lines()
  expect(shown).toHaveLength(3)
  const sentence = (w: string): string => w.charAt(0).toLocaleUpperCase(lang) + w.slice(1)
  expect(shown[0]).toContain(sentence(words.reasonShort.retry_exhausted))
  expect(shown[1]).toContain(sentence(words.reasonShort.no_sources))
  expect(shown[2]).toContain(sentence(words.reasonShort.stalled))
  expect(new Set(shown.map((s) => s.replace(/[0-9]+/g, ''))).size).toBe(3)
  for (const g of groups) expect(document.body.textContent).not.toContain(g.key as string)
})

test.each(LANGS)('%s: codes without words fold into one row of the other reasons, counts added, with no link', async (lang, words) => {
  await i18n.changeLanguage(lang)
  const linkOf = vi.fn((_g: StatsGroup) => null)
  render(<LossGroupList groups={[group('retry_exhausted', 9), group('mystery_a', 4), group('mystery_b', 2)]} linkOf={linkOf} empty="none" />)
  const shown = lines()
  expect(shown).toHaveLength(2)
  expect(shown[1]).toContain(words.group.other)
  expect(shown[1]).toContain('6')
  expect(document.body.textContent).not.toContain('mystery')
  expect(document.querySelectorAll('.lgroup svg')).toHaveLength(0)
  expect(linkOf.mock.calls.map(([g]) => (g as StatsGroup).key)).toEqual(['retry_exhausted'])
})

test.each(LANGS)('%s: calls without a recorded reason read as such', async (lang, words) => {
  await i18n.changeLanguage(lang)
  render(<LossGroupList groups={[group(null, 3)]} linkOf={() => null} empty="none" />)
  expect(lines()[0]).toContain(words.group.none)
})

test('a reason has its share of all the calls, how many, and when it last happened; the reasons without words share the latest of theirs', () => {
  const at = (g: StatsGroup, last: string | null): StatsGroup => ({ ...g, last_call_at: last })
  render(<LossGroupList groups={[at(group('retry_exhausted', 60), '2026-12-17T06:00:00.000000000Z'), at(group('stalled', 30), null), at(group('mystery_a', 6), '2026-12-17T01:00:00.000000000Z'), at(group('mystery_b', 4), '2026-12-17T03:00:00.000000000Z')]} linkOf={() => null} empty="none" />)
  const rows = [...document.querySelectorAll('.lgroup')]
  const cell = (cls: string) => rows.map((r) => r.querySelector(cls)?.textContent)
  expect(cell('.lgroup__pct')).toEqual(['60.0%', '30.0%', '10.0%'])
  expect(rows.map((r) => (r.querySelector('.lgroup__fill') as HTMLElement).style.width)).toEqual(['60%', '30%', '10%'])
  expect(cell('.lgroup__n')).toEqual(['60', '30', '10'])
  const clock = (iso: string) => `${String(new Date(iso).getHours()).padStart(2, '0')}:${String(new Date(iso).getMinutes()).padStart(2, '0')}`
  expect(cell('.lgroup__last')).toEqual([expect.stringContaining(clock('2026-12-17T06:00:00Z')), '—', expect.stringContaining(clock('2026-12-17T03:00:00Z'))])
  expect(document.querySelector('.lgroups--lost')).not.toBeNull()
})

test('with no group the empty line is shown, not a table', () => {
  const { container } = render(<LossGroupList groups={[]} linkOf={() => null} empty="没有" />)
  expect(container.textContent).toBe('没有')
})

/** The reason codes the gateway writes on a call that was not recovered: the closed set of the ledger's writer. */
function writtenCodes(): string[] {
  const text = readFileSync(join(process.cwd(), '..', 'internal/kernel/engine/records.go'), 'utf8')
  const body = text.slice(text.indexOf('func recordCode('), text.indexOf('func (c *run) emitCallEnd'))
  return [...new Set([...body.matchAll(/return "([a-z_]+)"/g)].map((m) => m[1] as string))]
}

test.each(LANGS)('%s: every reason code the gateway writes has words', (_lang, words) => {
  const codes = writtenCodes()
  expect(codes.length).toBeGreaterThanOrEqual(6)
  for (const code of codes) expect(Object.keys(words.reasonShort), code).toContain(code)
})

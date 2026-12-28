// A block that already shows an answer keeps it when a later read fails, and
// says so with the words of that failure through `StaleNote`. Before any answer
// the page has its title, and the words of the wait stand in a panel, as does
// the one sentence of a page that has nothing else to show.

import '../i18n'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act, render, waitFor } from '@testing-library/react'
import { afterEach, expect, test, vi } from 'vitest'
import { StaleNote } from '../components/blocks/DataState'
import type { AdminApi } from '../data/api'
import { recover } from '../data/poll'
import { createWorld } from '../mock/contract/world'
import { leaveApp, main, mountApp } from '../mock/harness'

vi.setConfig({ testTimeout: 30_000 })
afterEach(leaveApp)

const world = createWorld() as unknown as Record<string, (...a: unknown[]) => Promise<unknown>>
const LEDGER_ROUTES = new Set(['callsStats', 'calls', 'call'])
const at = (sel: string) => (): Element | null => main().querySelector(sel)
const panel = (title: string) => (): Element | null => [...main().querySelectorAll('.panel')].find((p) => p.querySelector('h2')?.textContent === title)?.querySelector('.panel__body') ?? null
const tiles = (): Element | null => main().querySelector('.scounts')?.parentElement ?? null
const TOP = ':scope > .empty-line'
const CARD = ':scope > .panel__body > .empty-line'

const BLOCKS: [block: string, path: string, route: keyof AdminApi, where: () => Element | null, words: string, kept: string, before: boolean][] = [
  ['the home hero metrics', '/', 'callsStats', at('.ov-hero__left'), TOP, '.ov-kpis', true],
  ['the home gateway status', '/', 'status', at('.ov-page'), TOP, '.ov-pulse', true],
  ['the projects list', '/projects', 'callsStats', at('.plist-body'), TOP, '.plist-rows', true],
  ['the project summary', '/projects/alpha', 'callsStats', at('.proj'), TOP, '.proj-hero', true],
  ['the project loss reasons', '/projects/beta', 'callsStats', panel('没救回来的原因'), TOP, '.lgroup__text', true],
  ['the project call list', '/projects/alpha?tab=calls', 'calls', at('.proj-calls'), TOP, '.proj-calls table', true],
  ['the project rules', '/projects/eval?tab=rules', 'config', at('.proj-rules'), TOP, '.rules', true],
  ['the calls tiles', '/calls', 'callsStats', tiles, TOP, '.scounts', true],
  ['the running count', '/calls', 'calls', tiles, TOP, '.scounts', true],
  ['the calls chart', '/calls', 'callsStats', at('.calls-page'), TOP, '.calls-page .vchart', true],
  ['the calls loss groups', '/calls?group=1', 'callsStats', panel('没救回来，按原因'), TOP, '.lgroup__text', true],
  ['the calls list', '/calls', 'calls', at('.calls-list'), TOP, '.calls-list table', true],
  ['the refused summary', '/calls/refused', 'callsStats', at('.page'), TOP, '.summary', true],
  ['the refused calls by key', '/calls/refused', 'callsStats', panel('按 key'), TOP, ':scope .lgroups__list', true],
  ['the refused calls by named project', '/calls/refused', 'callsStats', panel('按报的项目'), TOP, ':scope .lgroups__list', true],
  ['the refused call list', '/calls/refused', 'calls', panel('被拒的调用'), TOP, 'table', true],
  ['a call', '/calls/100007', 'call', at('.calls-detail'), TOP, '.calls-detail .ptabs', true],
  ['the account list', '/accounts', 'accounts', at('.acct-page'), TOP, '.acct-table table', true],
  ['the account stability strip', '/accounts', 'status', at('.acct-page'), TOP, '.acct-table', true],
  ['an account', '/accounts/glm-main', 'account', at('.acct-detail'), TOP, '.acct-detail .summary', true],
  ['the path of an account file', '/accounts/glm-main?tab=config', 'config', panel('账号文件'), TOP, ':scope pre', true],
  ['the projects of an account', '/accounts/glm-main', 'callsStats', panel('用它的项目'), TOP, ':scope table', false],
  ['the recent failures of an account', '/accounts/glm-main?tab=failures', 'calls', panel('最近失败'), TOP, ':scope table', true],
  ['the keys', '/settings?section=keys', 'config', at('.set-sec'), TOP, '.set-table table', true],
  ['the plugin slots', '/settings?section=plugins', 'plugins', at('.set-sec'), TOP, '.set-flow', true],
  ['the policies', '/settings?section=policies', 'config', at('.set-sec'), TOP, '.set-matrix table', true],
  ['the running gateway', '/settings?section=gateway', 'status', at('[aria-labelledby="set-process"]'), CARD, '[aria-labelledby="set-process"] .set-rows', false],
  ['the files the gateway reads', '/settings?section=gateway', 'config', at('[aria-labelledby="set-process"]'), CARD, '[aria-labelledby="set-process"] .set-rows', false],
  ['the forwarding switches', '/settings?section=gateway', 'config', at('[aria-labelledby="set-fwd"]'), CARD, '[aria-labelledby="set-fwd"] .set-rows', true],
]

test.each(BLOCKS)('%s at %s keeps what it shows when a later read of %s fails, under the words of that failure', async (_, path, route, where, words, kept, before) => {
  let failing = false
  const failure = LEDGER_ROUTES.has(route) ? { code: 'ledger_failed', status: 503 } : { code: 'internal', status: 500 }
  const said = LEDGER_ROUTES.has(route) ? '读取调用账本出错，详情见网关日志' : '网关暂时不可用'
  await mountApp(path, { [route]: (...a: unknown[]) => (failing ? Promise.reject({ ...failure }) : world[route](...a)) })
  const shown = (): Element | null => ((kept.startsWith(':scope') ? where() : main())?.querySelector(kept) ?? null)
  await waitFor(() => expect(shown()).not.toBeNull())
  expect(where()?.querySelector(words) ?? null).toBeNull()
  failing = true
  await act(() => recover())
  await waitFor(() => expect(where()?.querySelector(words)?.textContent).toContain(said))
  const note = where()?.querySelector(words) as Element
  const content = shown() as Element
  expect(note.compareDocumentPosition(content) & (before ? Node.DOCUMENT_POSITION_FOLLOWING : Node.DOCUMENT_POSITION_PRECEDING)).not.toBe(0)
})

const WAITS: [path: string, route: keyof AdminApi, title: string][] = [
  ['/calls', 'callsStats', '调用记录'],
  ['/calls', 'calls', '调用记录'],
  ['/calls/100007', 'call', '100007'],
  ['/calls/refused', 'callsStats', '被拒的调用'],
  ['/projects/alpha', 'callsStats', 'alpha'],
  ['/projects/alpha?tab=calls', 'calls', 'alpha'],
  ['/projects/alpha?tab=rules', 'config', 'alpha'],
  ['/accounts', 'accounts', '模型与账号'],
  ['/accounts/glm-main', 'account', 'glm-main'],
  ['/accounts/glm-main?tab=failures', 'calls', 'glm-main'],
  ['/accounts/glm-main?tab=failures', 'callsStats', 'glm-main'],
  ['/accounts/glm-main/edit', 'account', '编辑 glm-main'],
  ['/accounts/new', 'presets', '添加账号'],
  ['/accounts/new', 'accounts', '添加账号'],
  ['/settings?section=keys', 'config', '设置'],
  ['/settings?section=policies', 'config', '设置'],
  ['/settings?section=plugins', 'plugins', '设置'],
]

test.each(WAITS)('%s has its title while its first read of %s is out and once it failed, and the words stand in a panel or in the head of the page: those of the wait come a moment late, those of the failure at once', async (path, route, title) => {
  const fail: ((error: unknown) => void)[] = []
  await mountApp(path, { [route]: () => new Promise((_, no) => fail.push(no)) })
  const framed = (words: string, late: boolean): void => {
    expect(main().querySelector('h1')?.textContent).toContain(title)
    const lines = [...main().querySelectorAll('.empty-line')]
    const said = lines.filter((line) => line.textContent?.includes(words))
    expect(new Set(said.map((line) => line.classList.contains('late')))).toEqual(new Set([late]))
    expect(lines.filter((line) => line.closest('.panel, .page-head') === null)).toHaveLength(0)
  }
  await waitFor(() => framed('正在读取', true))
  await act(async () => fail.forEach((no) => no({ code: 'internal', status: 500 })))
  await waitFor(() => framed('网关暂时不可用', false))
})

const BACKWARDS = `from=${Date.UTC(2026, 11, 16, 6)}&to=${Date.UTC(2026, 11, 16, 5)}`

test.each([
  ['/calls?call_id=abc', '调用 ID 只含数字'],
  [`/calls?${BACKWARDS}`, '时间窗不对'],
  ['/calls/abc', '调用 ID 只含数字'],
  ['/calls/100007?process=12', '链接里的进程标识无效'],
  [`/calls/refused?${BACKWARDS}`, '时间窗不对'],
  [`/projects/alpha?${BACKWARDS}`, '时间窗不对'],
  ['/accounts/nobody', '没有账号 nobody'],
  ['/accounts/nobody/edit', '没有账号 nobody'],
  ['/accounts/new?preset=nothing', '没有预设 nothing'],
  ['/nowhere', '没有这个页面'],
])('%s has one sentence to say, "%s", and says it in a panel', async (path, words) => {
  await mountApp(path)
  await waitFor(() => expect([...main().querySelectorAll('.panel > .panel__body > .empty-line')].map((line) => line.textContent)).toEqual([expect.stringContaining(words)]))
  expect(main().querySelectorAll('.empty-line')).toHaveLength(1)
})

test.each(['/calls/refused', '/projects/alpha', '/accounts/glm-main?tab=failures'])('%s says in a panel that the ledger keeps nothing of the window', async (path) => {
  await mountApp(path, {
    callsStats: async (q) => {
      const a = (await world.callsStats(q)) as { window: { from: string; to: string } }
      return { ...a, window: { ...a.window, to: a.window.from } } as never
    },
  })
  await waitFor(() => expect([...main().querySelectorAll('.panel > .panel__body > .empty-line')].map((line) => line.textContent)).toEqual([expect.stringMatching(/没有账/)]))
  expect(main().querySelectorAll('.empty-line')).toHaveLength(1)
})

test('the counts of a list wrap into rows inside their strip at every width: none is cut off or scrolled away', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/blocks/blocks.css'), 'utf8')
  const rules = [...css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]*\.scounts?\b[^{}]*)\{([^{}]*)\}/g)]
  const strip = rules.filter(([, sel]) => sel.trim() === '.scounts').map(([, , body]) => body)
  expect(strip).toHaveLength(2)
  expect(strip[0]).toMatch(/flex-wrap:\s*wrap/)
  expect(strip[0]).toMatch(/max-width:\s*100%/)
  expect(strip[1]).toMatch(/width:\s*100%/)
  for (const [, sel, body] of rules) expect(body, sel).not.toMatch(/overflow|nowrap;?\s*flex|flex-wrap:\s*nowrap|scroll/)
})

test('the words of a wait are on the page at once and in sight after 150 milliseconds', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/ui/ui.css'), 'utf8')
  expect(css.match(/\.late\s*\{([^}]*)\}/)?.[1].trim()).toBe('animation: fade-in var(--dur-fast) var(--ease) 150ms both;')
  expect(css).toMatch(/@keyframes fade-in \{\s*from \{\s*opacity: 0;\s*\}\s*\}/)
})

test('the words of a failure in a panel without padding keep the panel inset', () => {
  const css = readFileSync(join(process.cwd(), 'src/components/blocks/blocks.css'), 'utf8')
  expect(css).toMatch(/\n\.panel__body--flush > \.empty-line\s*\{\s*padding:\s*12px 16px;\s*\}/)
})

test('the note says nothing before any answer or while the last read answered, and the failure once a later read fails', () => {
  const error = { code: 'ledger_failed', status: 503 }
  const { container, rerender } = render(<StaleNote query={{ data: undefined, isError: true, error }} />)
  expect(container.textContent).toBe('')
  rerender(<StaleNote query={{ data: {}, isError: false, error: null }} />)
  expect(container.textContent).toBe('')
  rerender(<StaleNote query={{ data: {}, isError: true, error }} />)
  expect(container.textContent).toContain('读取调用账本出错，详情见网关日志')
})

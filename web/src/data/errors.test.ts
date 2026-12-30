import '../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import i18n from 'i18next'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { DataState } from '../components/blocks/DataState'
import { en } from '../i18n/en'
import { zhCN } from '../i18n/zh-CN'
import { blockKey, DEFINITIVE_CODES } from './errors'
import { shouldRefetchOnFocus, shouldRetryQuery } from './hooks'

const F = (code: string, status: number, held?: true) => ({ code, status, ...(held ? { held } : {}) })
const BANS = ['banned', 'insecure_transport', 'cross_origin', 'remote_disabled']
const WORDS = {
  ledger_unavailable: '调用账本没有启用或配置有误，修正 ledger 插件配置后重新加载',
  ledger_not_ready: '调用账本正在启动扫描，稍后自动刷新',
  ledger_failed: '读取调用账本出错，详情见网关日志',
  pricing_unavailable: '计价没有启用，在配置里启用 pricing 插件后重新加载',
  call_not_found: '没找到这次调用：可能已过保留期，或刚结束还没入索引',
  account_not_found: '没有这个账号',
  event_not_found: '该事件已不存在，回列表重查',
  bad_request: '请求没被网关接受',
  gateway: '网关暂时不可用',
}
const TABLE: Array<[string, number, string, boolean, boolean]> = [
  ['ledger_unavailable', 503, 'block.ledger_unavailable', false, true],
  ['ledger_not_ready', 503, 'block.ledger_not_ready', false, false],
  ['ledger_failed', 503, 'block.ledger_failed', false, true],
  ['pricing_unavailable', 503, 'block.pricing_unavailable', false, false],
  ['call_not_found', 404, 'block.call_not_found', false, false],
  ['account_not_found', 404, 'block.account_not_found', false, false],
  ['event_not_found', 404, 'block.event_not_found', false, false],
  ['bad_request', 400, 'block.bad_request', false, false],
  ...BANS.map((c): [string, number, string, boolean, boolean] => [c, 403, `session.fault.${c}`, false, true]),
  ['network_error', 0, 'block.gateway', true, true],
  ['internal_error', 500, 'block.gateway', true, true],
  ['bad_answer', 200, 'block.gateway', true, true],
  ['http_503', 503, 'block.gateway', true, true],
]

afterEach(cleanup)

test.each(TABLE)('block words and retry rules of %s (%i)', async (code, status, key, retried, button) => {
  const error = F(code, status)
  expect(blockKey(error)).toBe(key)
  expect(shouldRetryQuery(0, error)).toBe(retried)
  expect(shouldRetryQuery(3, error)).toBe(false)
  if (code !== 'ledger_not_ready') expect(shouldRefetchOnFocus({ state: { error } })).toBe(retried)
  expect(shouldRetryQuery(0, F(code, 403, true))).toBe(false)
  for (const lang of ['zh-CN', 'en'] as const) {
    await i18n.changeLanguage(lang)
    render(createElement(DataState, { query: { isError: true, error, refetch: vi.fn() } }))
    const words = code in WORDS ? (lang === 'en' ? en.block[code as keyof typeof en.block] : WORDS[code as keyof typeof WORDS]) : key.startsWith('session.fault.') ? (lang === 'en' ? en : zhCN).session.fault[code as 'banned'] : lang === 'en' ? en.block.gateway : WORDS.gateway
    expect(screen.getByText(words), `${lang} ${code}`).toBeTruthy()
    if (code === 'bad_request') expect(document.body.textContent ?? '').toContain('bad_request · 400')
    else expect(document.body.textContent ?? '', `${lang} ${code} shows no reason code`).not.toContain(code)
    expect(screen.queryByRole('button') !== null, `${lang} ${code} button`).toBe(button)
    cleanup()
  }
})

const BODY = { snapshot_at: 's', window: {}, total: 0, offset: 0, limit: 1, rows: [] }
const STATUS = { version: 'v', process_start: 'p', snapshot_at: 's', in_flight: 0, queued: 0, accounts: { total: 0, callable: 0, needs_person: [] }, models_without_callable: [], running_projects: [], last_reload: null }
const answerOf = (status: number, body: unknown) => new Response(typeof body === 'string' ? body : JSON.stringify(body), { status })
const fail = (status: number, code: string) => answerOf(status, { error: { code, message: 'm' } })

const CAPS = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] }

async function rig(callsAnswer: () => Response | Error) {
  vi.resetModules()
  const session = await import('./session')
  const backend = await import('./backend')
  const http = await import('./http')
  const hooks = await import('./hooks')
  backend.injectBackend(http.backend)
  const answers = { calls: callsAnswer }
  const urls: string[] = []
  vi.stubGlobal('fetch', async (url: string) => {
    urls.push(url)
    const a =
      url === '/admin/v1/calls'
        ? answers.calls()
        : answerOf(200, url === '/admin/v1/capabilities' ? CAPS : url === '/admin/v1/presets' ? { presets: [] } : STATUS)
    if (a instanceof Error) throw a
    return a
  })
  await session.ensureSession('/')
  const client = new QueryClient({ defaultOptions: { queries: { retry: hooks.shouldRetryQuery, refetchOnWindowFocus: hooks.shouldRefetchOnFocus } } })
  const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, children)
  renderHook(() => ({ status: hooks.useStatus(), calls: hooks.useCallList({}) }), { wrapper })
  const calls = () => urls.filter((u) => u === '/admin/v1/calls').length
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
  const callsError = () => client.getQueryState(['calls', {}])?.error
  return { answers, calls, advance, callsError, client }
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

test.each([
  ['ledger_unavailable', () => fail(503, 'ledger_unavailable'), 1],
  ['ledger_failed', () => fail(503, 'ledger_failed'), 1],
  ['pricing_unavailable', () => fail(503, 'pricing_unavailable'), 1],
  ['call_not_found', () => fail(404, 'call_not_found'), 1],
  ['account_not_found', () => fail(404, 'account_not_found'), 1],
  ['bad_request', () => fail(400, 'bad_request'), 1],
  ['banned', () => fail(403, 'banned'), 1],
  ['network_error', () => new TypeError('offline'), 4],
  ['5xx', () => fail(500, 'internal_error'), 4],
  ['bad_answer', () => answerOf(200, '<html>'), 4],
])('real reads: %s makes %i request(s) in a minute', async (_name, answer, requests) => {
  const r = await rig(answer)
  await r.advance(60_000)
  expect(r.calls()).toBe(requests)
  expect(r.client.getQueryData(['status', {}])).toBeDefined()
})

test('ledger_not_ready: nothing for 10 seconds, then a read; a good answer ends the retrying and the other block stays', async () => {
  const r = await rig(() => fail(503, 'ledger_not_ready'))
  await r.advance(9999)
  expect(r.calls()).toBe(1)
  await r.advance(1)
  expect(r.calls()).toBe(2)
  r.answers.calls = () => answerOf(200, BODY)
  await r.advance(10_000)
  expect(r.calls()).toBe(3)
  expect(r.client.getQueryData(['calls', {}])).toMatchObject({ total: 0 })
  await r.advance(60_000)
  expect(r.calls()).toBe(3)
  expect(r.client.getQueryData(['status', {}])).toBeDefined()
})

test('ledger_not_ready that turns into ledger_failed stops retrying and keeps the failure', async () => {
  const r = await rig(() => fail(503, 'ledger_not_ready'))
  r.answers.calls = () => fail(503, 'ledger_failed')
  await r.advance(10_000)
  expect(r.calls()).toBe(2)
  await r.advance(60_000)
  expect(r.calls()).toBe(2)
  expect(r.callsError()).toMatchObject({ code: 'ledger_failed' })
  expect(r.client.getQueryData(['status', {}])).toBeDefined()
})

test('every definitive code and every ledger state has block words of its own in both languages', () => {
  const codes = [...new Set([...DEFINITIVE_CODES, 'ledger_unavailable', 'ledger_not_ready', 'ledger_failed'])]
  for (const code of codes) {
    expect(blockKey(F(code, 503)), code).toBe(`block.${code}`)
    for (const [lang, words] of [['zh-CN', zhCN.block], ['en', en.block]] as const) expect(typeof (words as Record<string, unknown>)[code], `${lang} ${code}`).toBe('string')
  }
})

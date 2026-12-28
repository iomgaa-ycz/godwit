import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const fail = () => json(500, { error: { code: 'internal_error', message: 'm' } })
const PRESETS = '/admin/v1/presets'
const CAPS = '/admin/v1/capabilities'
const CONFIG = '/admin/v1/config'
const STATS = '/admin/v1/calls/stats'
const CAPS_BODY = { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] }
const CONFIG_BODY = { config_path: 'c', accounts_dir: 'a', listen: 'l', models: [], policies: [], keys: [], auth_plugins: [], keys_listed: true, keys_complete: true, byok: false, proxy_set: false, forward_all_headers: false, expose_account_headers: false, records: {} }

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** A fresh module graph over a fetch double: a URL answers from `auto` or stays pending; the session starts confirmed. A read that fails is retried only after 40 s. */
async function rig() {
  vi.resetModules()
  const session = await import('./session')
  const backend = await import('./backend')
  const http = await import('./http')
  const hooks = await import('./hooks')
  backend.injectBackend(http.backend)
  const reqs: { url: string; answer(r: Response): void }[] = []
  const auto = new Map<string, () => Response>([[PRESETS, () => json(200, { presets: [] })], [CAPS, () => json(200, CAPS_BODY)]])
  vi.stubGlobal('fetch', (url: string) =>
    new Promise<Response>((resolve) => {
      reqs.push({ url, answer: resolve })
      const a = auto.get(url)
      if (a) resolve(a())
    }),
  )
  const client = new QueryClient({ defaultOptions: { queries: { retry: hooks.shouldRetryQuery, retryDelay: 40_000 } } })
  const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, children)
  session.setSessionEffects({ reset: () => {}, navigate: () => {} })
  await session.ensureSession('/')
  const flush = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms))
  const to = (prefix: string) => reqs.filter((q) => q.url.startsWith(prefix))
  /** The probe fails 31 s on, when a fresh answer no longer stands in for one. */
  const fault = async () => {
    await flush(31_000)
    auto.set(CAPS, fail)
    await act(() => session.ensureSession('/'))
    expect(session.sessionSnapshot().phase).toBe('faulted')
  }
  return { session, hooks, auto, to, flush, wrapper, fault }
}

test('a retry queued before the session faulted sends nothing; the read goes out when the session is back', async () => {
  const r = await rig()
  r.auto.set(CONFIG, fail)
  renderHook(() => r.hooks.useConfig(), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.to(CONFIG)).toHaveLength(1)
  await r.fault()
  await r.flush(60_000)
  expect(r.to(CONFIG)).toHaveLength(1)
  r.auto.set(CAPS, () => json(200, CAPS_BODY))
  r.auto.set(CONFIG, () => json(200, CONFIG_BODY))
  await act(() => r.session.ensureSession('/'))
  await r.flush(100)
  expect(r.to(CONFIG)).toHaveLength(2)
})

test('per-item reads waiting for their turn send nothing once the session faulted', async () => {
  const r = await rig()
  const queries = Array.from({ length: 5 }, (_, i) => ({ dimension: 'account' as const, project: `p${i}` }))
  renderHook(() => r.hooks.useCallsStatsQueries(queries), { wrapper: r.wrapper })
  await r.flush(100)
  expect(r.to(STATS)).toHaveLength(3)
  await r.fault()
  for (const q of r.to(STATS)) q.answer(fail())
  await r.flush(1000)
  expect(r.to(STATS)).toHaveLength(3)
})

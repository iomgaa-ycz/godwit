import { QueryClient, QueryClientProvider, QueryObserver, type QueryKey } from '@tanstack/react-query'
import { act, cleanup, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, expect, test, vi } from 'vitest'
import { refreshKeys, useWrite } from './hooks'
import { planLogin, type WriteClass, type WriteKind } from './views/writes'

afterEach(cleanup)
const KEYS: Record<string, QueryKey> = {
  accounts: ['accounts', {}],
  'account(a)': ['account', { id: 'a' }],
  'account(b)': ['account', { id: 'b' }],
  status: ['status', {}],
  events: ['events', {}],
  config: ['config', {}],
  plugins: ['plugins', {}],
  presets: ['presets', {}],
  calls: ['calls', {}],
  calls_stats: ['calls_stats', {}],
}
const settle = () => new Promise((resolve) => setTimeout(resolve, 15))

/** Every key has a real observer inside its fresh period, so only a mark-stale of that key can make it read again. */
function cache() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } })
  const reads: Record<string, number> = {}
  for (const [name, queryFn] of Object.entries(KEYS)) {
    reads[name] = 0
    client.setQueryData(queryFn, name)
    new QueryObserver(client, {
      queryKey: queryFn,
      queryFn: () => {
        reads[name]++
        return name
      },
      staleTime: 60_000,
    }).subscribe(() => undefined)
  }
  const wrapper = ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, children)
  const cached = (name: string) => client.getQueryCache().find({ queryKey: KEYS[name], exact: true }) !== undefined
  const expectOnly = (marked: readonly string[], removed: readonly string[] = []) => {
    for (const name of Object.keys(KEYS)) {
      expect(reads[name], `${name} read again`).toBe(marked.includes(name) ? 1 : 0)
      expect(cached(name), `${name} cached`).toBe(!removed.includes(name))
    }
  }
  return { client, wrapper, expectOnly }
}

const F = (code: string, status: number) => ({ code, status })
const [NET, BAD] = [F('network_error', 0), F('bad_answer', 200)]
const ALL = ['accounts', 'account(a)', 'status', 'events']
const RELOAD = ['config', 'plugins', 'presets', 'status', 'events', 'accounts', 'account(a)', 'account(b)']
type Row = [WriteKind, string, { code: string; status: number } | null, readonly string[], boolean, WriteClass]

const fileRows = (kind: 'create' | 'update'): Row[] => [
  [kind, '200', null, ALL, false, 'A'],
  ...['invalid_account', 'unknown_preset', 'adapter_unavailable', 'bad_request'].map((c): Row => [kind, `400 ${c}`, F(c, 400), [], false, 'N']),
  [kind, '409 account_changed', F('account_changed', 409), ['accounts', 'account(a)'], false, 'N'],
  [kind, '409 account_refused', F('account_refused', 409), ALL, false, 'V'],
  [kind, '500 account_write_failed', F('account_write_failed', 500), ALL, false, 'V'],
  [kind, '500 internal_error', F('internal_error', 500), ALL, false, 'V'],
  [kind, '503 reload_unavailable', F('reload_unavailable', 503), ALL, false, 'U'],
  [kind, '504 reload_timeout', F('reload_timeout', 504), ALL, false, 'U'],
  [kind, 'network error', NET, ALL, false, 'U'],
  [kind, 'bad_answer', BAD, ALL, false, 'U'],
]
const actionRows = (kind: 'refresh' | 'clear' | 'restore', never: string, unsupported: string, unavailable: string, busy: string): Row[] => [
  [kind, '200', null, ALL, false, 'A'],
  [kind, '404 account_not_found', F('account_not_found', 404), ['accounts'], true, 'N'],
  [kind, '400 template_account', F('template_account', 400), [], false, 'N'],
  [kind, `400 ${unsupported}`, F(unsupported, 400), [], false, 'N'],
  [kind, '409 generation_changed', F('generation_changed', 409), ALL, false, 'N'],
  [kind, `409 ${busy}`, F(busy, 409), ['accounts', 'account(a)'], false, 'N'],
  [kind, `503 ${unavailable}`, F(unavailable, 503), [], false, 'N'],
  [kind, '500 internal_error', F('internal_error', 500), ALL, false, 'U'],
  [kind, `network error (${never})`, NET, ALL, false, 'U'],
  [kind, 'bad_answer', BAD, ALL, false, 'U'],
]
const deleteRows: Row[] = [
  ['delete', '200', null, ['accounts', 'status', 'events'], true, 'A'],
  ['delete', '404 account_not_found', F('account_not_found', 404), ['accounts', 'status', 'events'], true, 'N'],
  ['delete', '409 account_changed', F('account_changed', 409), ALL, false, 'N'],
  ['delete', '409 account_refused', F('account_refused', 409), ALL, false, 'V'],
  ['delete', '500 internal_error', F('internal_error', 500), ALL, false, 'V'],
  ['delete', '503 reload_unavailable', F('reload_unavailable', 503), ALL, false, 'U'],
  ['delete', '504 reload_timeout', F('reload_timeout', 504), ALL, false, 'U'],
  ['delete', 'network error', NET, ALL, false, 'U'],
  ['delete', 'bad_answer', BAD, ALL, false, 'U'],
]
const reloadRows: Row[] = [
  ['reload', '200', null, RELOAD, false, 'A'],
  ['reload', '503 reload_unavailable', F('reload_unavailable', 503), RELOAD, false, 'U'],
  ['reload', '504 reload_timeout', F('reload_timeout', 504), RELOAD, false, 'U'],
  ['reload', 'network error', NET, RELOAD, false, 'U'],
]
const ROWS: Row[] = [
  ...fileRows('create'),
  ['create', '409 account_exists', F('account_exists', 409), ['accounts'], false, 'N'],
  ...fileRows('update'),
  ['update', '404 account_not_found', F('account_not_found', 404), ['accounts'], true, 'N'],
  ...deleteRows,
  ...actionRows('refresh', 'refresh', 'discovery_unsupported', 'discovery_unavailable', 'discovery_in_progress'),
  ...actionRows('clear', 'clear', 'restore_unsupported', 'restore_unavailable', 'restore_in_progress'),
  ...actionRows('restore', 'restore', 'restore_unsupported', 'restore_unavailable', 'restore_in_progress'),
  ...reloadRows,
]

test.each(ROWS)('matrix: %s %s', async (kind, _answer, failure, marked, removed, cls) => {
  const { wrapper, expectOnly } = cache()
  const write = vi.fn(() => (failure === null ? Promise.resolve('done') : Promise.reject(failure)))
  const { result } = renderHook(() => useWrite(kind, () => 'a', write), { wrapper })
  await act(async () => void (await result.current[0]()))
  await act(settle)
  expect(result.current[1].cls).toBe(cls)
  expect(result.current[1].error).toBe(failure?.code ?? null)
  expectOnly(marked, removed ? ['account(a)'] : [])
  expect(write).toHaveBeenCalledTimes(1)
})

const LOGIN: Array<[string, string | undefined, string[], WriteClass]> = [
  ['done', undefined, ALL, 'A'],
  ...['write_uncertain', 'account_write_failed', 'account_changed', 'account_refused', 'internal_error'].map((e): [string, string, string[], WriteClass] => ['failed', e, ALL, 'V']),
  ['failed', 'account_exists', ['accounts'], 'N'],
  ...['denied', 'token_exchange_failed', 'upstream_failed', 'invalid_account', 'adapter_unavailable'].map((e): [string, string, string[], WriteClass] => ['failed', e, [], 'N']),
  ...['pending', 'writing', 'expired', 'cancelled'].map((s): [string, undefined, string[], WriteClass] => [s, undefined, [], 'N']),
]
test.each(LOGIN)('codex login row: status %s error %s', async (status, error, marked, cls) => {
  const { client, expectOnly } = cache()
  const plan = planLogin(status, error, 'a')
  expect(plan.cls).toBe(cls)
  await refreshKeys(client, plan.refresh)
  await settle()
  expectOnly(marked)
})

test('refreshKeys cancels every key, waits for all of them, and only then invalidates', async () => {
  const client = new QueryClient()
  const log: string[] = []
  vi.spyOn(client, 'cancelQueries').mockImplementation(async (filters) => {
    log.push(`cancel ${JSON.stringify(filters?.queryKey)}`)
    await settle()
    log.push('cancelled')
  })
  vi.spyOn(client, 'invalidateQueries').mockImplementation(async (filters) => {
    log.push(`invalidate ${JSON.stringify(filters?.queryKey)}`)
  })
  await refreshKeys(client, [['accounts'], ['status']])
  expect(log).toEqual(['cancel ["accounts"]', 'cancel ["status"]', 'cancelled', 'cancelled', 'invalidate ["accounts"]', 'invalidate ["status"]'])
})

test.each([
  ['a first read with no data is in flight: the old answer is not taken as fresh', false],
  ['an older read is in flight over cached data', true],
])('after a write, %s', async (_name, seeded) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const key: QueryKey = ['account', { id: 'a' }]
  const open: Array<(value: string) => void> = []
  const queryFn = () => new Promise<string>((resolve) => open.push(resolve))
  if (seeded) client.setQueryData(key, 'seed')
  const observer = new QueryObserver(client, { queryKey: key, queryFn, staleTime: 60_000 })
  observer.subscribe(() => undefined)
  if (seeded) void observer.refetch()
  await vi.waitFor(() => expect(open).toHaveLength(1))
  const done = refreshKeys(client, [key])
  await vi.waitFor(() => expect(open).toHaveLength(2))
  open[1]('after#2')
  open[0]('before#1')
  await done
  await settle()
  expect(client.getQueryData(key)).toBe('after#2')
  expect(open).toHaveLength(2)
})

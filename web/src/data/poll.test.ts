import { QueryClient, QueryObserver, type QueryKey } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

const URL_ = { presets: '/admin/v1/presets', capabilities: '/admin/v1/capabilities', accounts: '/admin/v1/accounts' }
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })
const OK: Record<string, unknown> = {
  [URL_.presets]: { presets: [] },
  [URL_.capabilities]: { initialized: true, authenticated: true, must_change_password: false, actor: null, features: { ledger: true, events: true, team: false, pricing: false, budgets: false }, permissions: ['accounts.manage', 'accounts.read_all', 'calls.read_all', 'gateway.read', 'gateway.reload', 'projects.read_all'] },
  [URL_.accounts]: { snapshot_at: 's', discovery_storage: 'memory', accounts: [] },
}

let visibility = 'visible'
beforeEach(() => {
  visibility = 'visible'
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility })
  vi.useFakeTimers()
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** A fresh module graph over a fetch double: `answer` decides each request's response. */
async function rig() {
  vi.resetModules()
  const session = await import('./session')
  const backend = await import('./backend')
  const http = await import('./http')
  const poll = await import('./poll')
  backend.injectBackend(http.backend)
  const answer = { current: (url: string): Response | Error => json(200, OK[url]) }
  vi.stubGlobal('fetch', async (url: string) => {
    const a = answer.current(url)
    if (a instanceof Error) throw a
    return a
  })
  return { session, http, poll, answer }
}
type Rig = Awaited<ReturnType<typeof rig>>
type Phase = 'unknown' | 'in' | 'out' | 'faulted'
async function enter(r: Rig, phase: Phase): Promise<void> {
  if (phase === 'faulted') {
    r.answer.current = () => json(503, { error: { code: 'unavailable', message: 'm' } })
    await r.session.ensureSession('/x')
  } else if (phase !== 'unknown') {
    await r.http.routes.presets()
    if (phase === 'out') {
      r.answer.current = () => json(401, { error: { code: 'unauthorized', message: 'm' } })
      await r.http.routes.accounts().catch(() => undefined)
    }
  }
  r.answer.current = (url) => json(200, OK[url])
  expect(r.session.sessionSnapshot().phase).toBe(phase)
}
/** A real observer on `key`, so the key is active while the scheduler runs. */
const watch = (client: QueryClient, key: QueryKey, queryFn: () => Promise<unknown> | unknown = () => 'x') => new QueryObserver(client, { queryKey: key, queryFn, staleTime: Infinity, retry: false })

test.each([
  ['in', 3],
  ['unknown', 0],
  ['out', 0],
  ['faulted', 0],
] as const)('the scheduler calls run(key) only when signed in: phase %s runs %i times', async (phase, runs) => {
  const r = await rig()
  await enter(r, phase)
  const client = new QueryClient()
  const key = ['accounts', {}]
  const unsubscribe = watch(client, key).subscribe(() => undefined)
  const run = vi.fn(async () => undefined)
  r.poll.createPoller(run).start(key, 3000)
  await vi.advanceTimersByTimeAsync(9000)
  expect(run).toHaveBeenCalledTimes(runs)
  unsubscribe()
})

test('a hidden page schedules nothing and a page shown again resumes by itself', async () => {
  const r = await rig()
  await enter(r, 'in')
  const client = new QueryClient()
  const key = ['status', {}]
  watch(client, key).subscribe(() => undefined)
  const run = vi.fn(async () => undefined)
  r.poll.createPoller(run).start(key, 3000)
  await vi.advanceTimersByTimeAsync(3000)
  expect(run).toHaveBeenCalledTimes(1)
  visibility = 'hidden'
  await vi.advanceTimersByTimeAsync(30_000)
  expect(run).toHaveBeenCalledTimes(1)
  visibility = 'visible'
  await vi.advanceTimersByTimeAsync(3000)
  expect(run).toHaveBeenCalledTimes(2)
})

test.each(['banned', 'insecure_transport', 'cross_origin', 'remote_disabled'])('a %s answer stops run(key) at the scheduler itself; the user retry starts it again', async (code) => {
  const r = await rig()
  await enter(r, 'in')
  const client = new QueryClient()
  const key = ['accounts', {}]
  const observer = watch(client, key, () => r.http.routes.accounts())
  observer.subscribe(() => undefined)
  const run = vi.fn(async () => undefined)
  r.poll.createPoller(run).start(key, 3000)
  await vi.advanceTimersByTimeAsync(3000)
  expect(run).toHaveBeenCalledTimes(1)
  r.answer.current = () => json(403, { error: { code, message: 'm' } })
  await observer.refetch()
  expect(r.poll.activeHold()?.code).toBe(code)
  await vi.advanceTimersByTimeAsync(30_000)
  expect(run).toHaveBeenCalledTimes(1)
  await r.poll.retryHold()
  await vi.advanceTimersByTimeAsync(3000)
  expect(run).toHaveBeenCalledTimes(2)
})

test('one key has one timer: the shortest ask wins, and it is not stacked with the longer one', async () => {
  const r = await rig()
  await enter(r, 'in')
  const run = vi.fn(async () => undefined)
  const poller = r.poll.createPoller(run)
  const key = ['status', {}]
  poller.start(key, 15_000)
  const stopFast = poller.start(key, 3000)
  await vi.advanceTimersByTimeAsync(15_000)
  expect(run).toHaveBeenCalledTimes(5)
  stopFast()
  run.mockClear()
  await vi.advanceTimersByTimeAsync(14_999)
  expect(run).toHaveBeenCalledTimes(0)
  await vi.advanceTimersByTimeAsync(1)
  expect(run).toHaveBeenCalledTimes(1)
})

test('serial: the next run is armed only after the last one ended, even when another observer arrives meanwhile; a failed run is tried again; a stopped key is silent', async () => {
  const r = await rig()
  await enter(r, 'in')
  const open: Array<(failed: boolean) => void> = []
  const run = vi.fn(() => new Promise<void>((resolve, reject) => open.push((failed) => (failed ? reject(new Error('down')) : resolve()))))
  const poller = r.poll.createPoller(run)
  const stop = poller.start(['accounts', {}], 3000)
  await vi.advanceTimersByTimeAsync(30_000)
  const stopFast = poller.start(['accounts', {}], 1000)
  await vi.advanceTimersByTimeAsync(30_000)
  expect(run).toHaveBeenCalledTimes(1)
  open[0](true)
  await vi.advanceTimersByTimeAsync(999)
  expect(run).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(run).toHaveBeenCalledTimes(2)
  open[1](false)
  stop()
  stopFast()
  await vi.advanceTimersByTimeAsync(30_000)
  expect(run).toHaveBeenCalledTimes(2)
})

const A: QueryKey = ['calls', { segment: 'running', limit: 100 }]
const B: QueryKey = ['calls', { segment: 'running', limit: 100, phase: 'queued' }]
async function tally(live: { A: boolean; B: boolean }, scheduled: QueryKey[]): Promise<{ A: number; B: number }> {
  const r = await rig()
  await enter(r, 'in')
  const client = new QueryClient()
  const hits = { A: 0, B: 0 }
  for (const [name, key] of [['A', A], ['B', B]] as const) {
    client.setQueryData(key, name)
    const unsubscribe = watch(client, key, () => {
      hits[name]++
      return name
    }).subscribe(() => undefined)
    if (!live[name]) unsubscribe()
  }
  for (const key of scheduled) r.poll.pollerFor(client).start(key, 3000)
  await vi.advanceTimersByTimeAsync(3000)
  return hits
}

test.each([
  ['both keys active, each scheduled once: each read once, no prefix spill', { A: true, B: true }, [A, B], { A: 1, B: 1 }],
  ['scheduling A reads A and not the longer key B that merely extends it', { A: true, B: false }, [A], { A: 1, B: 0 }],
  ['a cached query with no observer left is not read', { A: false, B: true }, [A], { A: 0, B: 0 }],
])('production run: %s', async (_name, live, scheduled, expected) => {
  expect(await tally(live, scheduled)).toEqual(expected)
})

test('production run is written with exact and active (auxiliary source check)', () => {
  const source = readFileSync(join(process.cwd(), 'src/data/poll.ts'), 'utf8')
  expect(source).toMatch(/refetchQueries\(\{[^}]*exact: true[^}]*type: 'active'[^}]*\}\)/)
})

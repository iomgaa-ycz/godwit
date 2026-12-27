// The queries the pages read. One hook per management route, each keyed
// `[route name, normalized params]`. A query's `data` is undefined until the
// first answer, so a page draws its loading and failed states from it.

import { type Query, type QueryClient, type QueryFunctionContext, type QueryKey, useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useState, useSyncExternalStore } from 'react'
import type { AdminApi, CallDetail, CallsQuery, EventsQuery, ReadOptions, StatsQuery } from './api'
import type { PresetsView } from './contract'
import { loadBackend, type Backend } from './backend'
import { liveNow } from './clock'
import { asFailure, failureCode, isDefinitive, isHeld, type Failure } from './errors'
import { activeHold, bindClient, peekHold, pollerFor, recoveredBy, subscribeHold } from './poll'
import { errorCode } from './pure'
import { refreshKeys } from './refresh'
import { isPermanent, isSuperseded, sessionSnapshot, superseded, useSession } from './session'
import { planWrite, type WriteClass, type WriteKind } from './views/writes'

export { refreshKeys }

/**
 * The read-only check after a write nobody confirmed. The queries that take
 * part are those the refresh reaches (a key matches by prefix, an unwatched or
 * disabled query is not read); the answer is true only when at least one took
 * part and every one of them was answered anew this round. A read the session
 * gate stopped, a ban, or a retry that ran out leaves the question open.
 */
export async function checkKeys(client: QueryClient, keys: readonly QueryKey[]): Promise<boolean> {
  const taking = new Map<Query, number>()
  for (const queryKey of keys) for (const q of client.getQueryCache().findAll({ queryKey })) if (q.isActive()) taking.set(q, q.state.dataUpdateCount)
  await refreshKeys(client, keys)
  return taking.size > 0 && [...taking].every(([q, n]) => q.state.status === 'success' && q.state.dataUpdateCount > n)
}

/**
 * A refusal, a 401 and a held read do not change on a retry, a definite answer
 * (no such account, ledger off) does not either, and a superseded request is
 * not a failure at all.
 */
export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  return !isPermanent(error) && !isSuperseded(error) && !isHeld(error) && !isDefinitive(error) && failureCode(error) !== 'ledger_not_ready' && failureCount < 3
}

/** The same on a window focus. */
export function shouldRefetchOnFocus(query: { state: { error: unknown } }): boolean {
  const e = query.state.error
  return !isPermanent(e) && !isSuperseded(e) && !isHeld(e) && !isDefinitive(e)
}

const norm = (params: object | undefined): Record<string, unknown> => {
  const out: Record<string, unknown> = {}
  for (const k of Object.keys(params ?? {}).sort()) {
    const v = (params as Record<string, unknown>)[k]
    if (v !== undefined) out[k] = v
  }
  return out
}
const keyOf = (name: string, params?: object): QueryKey => [name, norm(params)]

/**
 * The query function of every read. A ban in force sends nothing, nor does a
 * session that is faulted or over: a retry queued before it, or a read that
 * waited for its turn, ends there as a cancel. The phase before the first probe
 * answers does not block, so a first read sent early stands. A read that
 * answers after the session changed ends as a real cancel back to the state
 * before the fetch: no error, no data, idle.
 */
const failedIn = new WeakMap<object, string>()

/** The route a failed read was for, so a development build can name it beside a 400. */
export const failedRoute = (error: unknown): string | undefined => (typeof error === 'object' && error !== null ? failedIn.get(error) : undefined)

function guarded<T>(read: (backend: Backend, options: ReadOptions) => Promise<T>) {
  return async ({ client, queryKey, signal }: QueryFunctionContext): Promise<T> => {
    const hold = activeHold()
    if (hold) throw { code: hold.code, status: 403, held: true } satisfies Failure
    try {
      const { phase } = sessionSnapshot()
      if (phase === 'faulted' || phase === 'out') throw superseded()
      return await read(await loadBackend(), { signal })
    } catch (error) {
      if (typeof error === 'object' && error !== null && !failedIn.has(error)) failedIn.set(error, String(queryKey[0]))
      if (isSuperseded(error) && !signal.aborted) client.getQueryCache().find({ queryKey, exact: true })?.cancel({ revert: true, silent: true })
      throw error
    }
  }
}

function useBind(): QueryClient {
  const client = useQueryClient()
  useEffect(() => bindClient(client), [client])
  return client
}

/** Poll `key` every `ms` while a page watches it; `null` stops. */
function usePoll(key: QueryKey, ms: number | null): void {
  const client = useQueryClient()
  const id = JSON.stringify(key)
  useEffect(() => (ms === null ? undefined : pollerFor(client).start(JSON.parse(id) as QueryKey, ms)), [client, id, ms])
}

interface Opts {
  enabled?: boolean
  /** Poll interval in ms. */
  every?: number
}
interface RouteOpts<T> extends Opts {
  /** What to show while the key changes and the new answer is not in yet: the last answer, or nothing. */
  hold?: (last: T | undefined) => T | undefined
}
const FAST = 5_000
const LEDGER = 10_000
const SLOW = 60_000
const LEDGER_RETRY_MS = 10_000

/** One read of the gateway: its key, how long an answer stands in for a new one, and the route it asks. A hook watches it; `readAhead` asks it before anyone does. */
export interface Read<T> {
  key: QueryKey
  staleTime: number
  ask(api: AdminApi, options: ReadOptions): Promise<T>
}
const read = <T>(name: string, params: object | undefined, staleTime: number, ask: Read<T>['ask']): Read<T> => ({ key: keyOf(name, params), staleTime, ask })

/** The routes the pages read, one builder each. */
export const reads = {
  status: () => read('status', undefined, FAST, (a, o) => a.status(o)),
  config: () => read('config', undefined, SLOW, (a, o) => a.config(o)),
  plugins: () => read('plugins', undefined, SLOW, (a, o) => a.plugins(o)),
  accounts: () => read('accounts', undefined, FAST, (a, o) => a.accounts(o)),
  account: (id: string) => read('account', { id }, FAST, (a, o) => a.account(id, o)),
  presets: () => read('presets', undefined, SLOW, (a, o) => a.presets(o)),
  calls: (query: CallsQuery) => read('calls', query, LEDGER, (a, o) => a.calls(query, o)),
  callsStats: (query: StatsQuery) => read('calls_stats', query, LEDGER, (a, o) => a.callsStats(query, o)),
  events: (query: EventsQuery) => read('events', query, LEDGER, (a, o) => a.events(query, o)),
}

/**
 * Asks ahead of the page that will read them. Answers that still stand are not
 * asked for again, and a failure is told to nobody: the page then reads for
 * itself. While a ban holds, or no session is known to be there, nothing is sent.
 */
export function readAhead(client: QueryClient, list: readonly Read<unknown>[]): void {
  if (sessionSnapshot().phase !== 'in' || activeHold()) return
  for (const r of list) void client.prefetchQuery({ queryKey: r.key, queryFn: guarded(r.ask), staleTime: r.staleTime })
}

/** Keeps the presets a session check read, so that the first page that needs them has them. */
export const keepPresets = (client: QueryClient, answer: PresetsView): void => void client.setQueryData(reads.presets().key, answer)

function useRead<T>({ key: queryKey, staleTime, ask }: Read<T>, opts: RouteOpts<T> = {}) {
  useBind()
  const { phase } = useSession()
  const on = (opts.enabled ?? true) && phase === 'in'
  const query = useQuery({ queryKey, queryFn: guarded(ask), staleTime, enabled: on, ...(opts.hold ? { placeholderData: opts.hold as never } : {}) })
  const waitingLedger = failureCode(query.error) === 'ledger_not_ready'
  const gone = failureCode(query.error) === 'account_not_found'
  usePoll(queryKey, on && !gone ? (waitingLedger ? LEDGER_RETRY_MS : (opts.every ?? null)) : null)
  return query
}

export const useStatus = (opts?: Opts) => useRead(reads.status(), opts)
export const useConfig = (opts?: Opts) => useRead(reads.config(), opts)
export const usePlugins = (opts?: Opts) => useRead(reads.plugins(), opts)
export const useAccounts = (opts?: Opts) => useRead(reads.accounts(), opts)
export const useAccount = (id: string, opts?: Opts) => useRead(reads.account(id), { ...opts, enabled: (opts?.enabled ?? true) && id !== '' })
/** Presets are read on demand: a page asks only when a row needs one. */
export const usePresets = (opts?: Opts) => useRead(reads.presets(), opts)
export const useCallList = (query: CallsQuery, opts?: Opts) => useRead(reads.calls(query), opts)
export const useCallsStats = (query: StatsQuery, opts?: Opts) => useRead(reads.callsStats(query), opts)
export const useEvents = (query: EventsQuery, opts?: Opts) => useRead(reads.events(query), opts)

const EVENT_POLL_MS = 10_000

/**
 * One event's detail. Read once and kept (an answer for an event that ended does not change); with `live` it is
 * read again every ten seconds while the event is still going on, and the answer of an ended event stops that.
 * An event that is not there is not read again.
 */
export function useEvent(id: string, opts?: Opts & { live?: boolean }) {
  const live = opts?.live === true
  const enabled = (opts?.enabled ?? true) && id !== ''
  const query = useRead(read('event', { id }, live ? FAST : Number.POSITIVE_INFINITY, (a, o) => a.event(id, o)), { ...opts, enabled })
  usePoll(keyOf('event', { id }), enabled && live && query.data?.event.ended_at === null && failureCode(query.error) !== 'event_not_found' ? EVENT_POLL_MS : null)
  return query
}

const STATS_AT_ONCE = 3
let statsActive = 0
const statsWaiting: (() => void)[] = []

/** At most three per-request stats reads run at once, whether they are first reads, refetches or retries; the rest wait their turn in order, and a read that is cancelled leaves the line and frees its place. */
async function inTurn<T>(signal: AbortSignal, run: () => Promise<T>): Promise<T> {
  if (statsActive < STATS_AT_ONCE) statsActive++
  else {
    await new Promise<void>((go, stop) => {
      const turn = () => {
        signal.removeEventListener('abort', leave)
        go()
      }
      const leave = () => {
        statsWaiting.splice(statsWaiting.indexOf(turn), 1)
        stop(signal.reason)
      }
      if (signal.aborted) return stop(signal.reason)
      statsWaiting.push(turn)
      signal.addEventListener('abort', leave, { once: true })
    })
  }
  let freed = false
  const release = () => {
    if (freed) return
    freed = true
    signal.removeEventListener('abort', release)
    const next = statsWaiting.shift()
    if (next) next()
    else statsActive--
  }
  signal.addEventListener('abort', release, { once: true })
  try {
    return await run()
  } finally {
    release()
  }
}

/** One stats query per request, in the caller's order; at most three of them read at once, and one that waits for the ledger is read again every ten seconds. */
export function useCallsStatsQueries(queries: StatsQuery[]) {
  useBind()
  const client = useQueryClient()
  const { phase } = useSession()
  const results = useQueries({
    queries: queries.map((q) => {
      const { key: queryKey, staleTime, ask } = reads.callsStats(q)
      const run = guarded(ask)
      return { queryKey, queryFn: (ctx: QueryFunctionContext) => inTurn(ctx.signal, () => run(ctx)), staleTime, enabled: phase === 'in' }
    }),
  })
  const waiting = JSON.stringify(queries.filter((_, i) => failureCode(results[i]?.error) === 'ledger_not_ready').map((q) => reads.callsStats(q).key))
  useEffect(() => {
    const stops = (JSON.parse(waiting) as QueryKey[]).map((key) => pollerFor(client).start(key, LEDGER_RETRY_MS))
    return () => stops.forEach((stop) => stop())
  }, [client, waiting])
  return results
}

/** True while a ban holds the reads (the banner and the blocks say so). */
export function useHold(): { code: string } | null {
  return useSyncExternalStore(subscribeHold, peekHold)
}

/** One call's record by `<id>@<process_start>` (or the bare id of an old link); an in-flight call is read again every three seconds until it ends. */
export function useCallDetail(id: string, process: string | undefined, opts?: Opts) {
  const ref = process === undefined ? id : `${id}@${process}`
  const hold = (last: CallDetail | undefined) => (last?.id === id && (process === undefined || last.process_start === process) ? last : undefined)
  const query = useRead(read('call', { id, process }, LEDGER, (a, o) => a.call(ref, o)), { ...opts, enabled: (opts?.enabled ?? true) && id !== '', hold })
  const inFlight = query.data !== undefined && query.data.ended_at === null
  usePoll(keyOf('call', { id, process }), inFlight && (opts?.enabled ?? true) ? 3_000 : null)
  return query
}

/** The live clock for countdowns, re-rendering every `intervalMs`; a reduced-motion preference stops animations, never the time. */
export function useLiveNow(intervalMs = 1000): number {
  const [now, setNow] = useState(liveNow)
  useEffect(() => {
    const id = window.setInterval(() => setNow(liveNow()), intervalMs)
    return () => window.clearInterval(id)
  }, [intervalMs])
  return now
}

// ---------------------------------------------------------------------------
// Writes

export interface ActionState<R> {
  pending: boolean
  result: R | null
  /** The failure's code, or null. */
  error: string | null
  failure: Failure | null
  cls: WriteClass | null
}
const IDLE: ActionState<never> = { pending: false, result: null, error: null, failure: null, cls: null }

/**
 * Run a write and track it: `const [run, state, reset] = useAction(fn)`;
 * `run(...)` resolves to the result or null on error (`state.error` is the
 * code). It marks nothing stale; `useWrite` does that by the matrix.
 */
export function useAction<A extends unknown[], R>(fn: (...args: A) => Promise<R>): [(...args: A) => Promise<R | null>, ActionState<R>, () => void] {
  const [state, setState] = useState<ActionState<R>>(IDLE)
  const run = useCallback(
    async (...args: A) => {
      setState({ ...IDLE, pending: true })
      try {
        const r = await fn(...args)
        setState({ ...IDLE, result: r })
        return r
      } catch (e) {
        setState(isSuperseded(e) ? IDLE : { ...IDLE, error: errorCode(e), failure: asFailure(e) })
        return null
      }
    },
    [fn],
  )
  const reset = useCallback(() => setState(IDLE), [])
  return [run, state, reset]
}

/** A write that marks the cache by the invalidation matrix once it ends, however it ended. */
export function useWrite<A extends unknown[], R>(kind: WriteKind, acctOf: (...args: A) => string, fn: (...args: A) => Promise<R>): [(...args: A) => Promise<R | null>, ActionState<R>, () => void] {
  const client = useQueryClient()
  const [state, setState] = useState<ActionState<R>>(IDLE)
  const run = useCallback(
    async (...args: A) => {
      setState({ ...IDLE, pending: true })
      const acct = acctOf(...args)
      let result: R | null = null
      let failed: unknown = null
      try {
        result = await fn(...args)
      } catch (e) {
        failed = e
      }
      if (failed !== null && isSuperseded(failed)) {
        setState(IDLE)
        return null
      }
      const plan = planWrite(kind, acct, failed)
      for (const key of plan.remove) client.removeQueries({ queryKey: key, exact: true })
      const covered = failed === null && recoveredBy(result)
      if (plan.refresh.length > 0 && !covered) void refreshKeys(client, plan.refresh)
      setState(failed === null ? { ...IDLE, result, cls: plan.cls } : { ...IDLE, error: errorCode(failed), failure: asFailure(failed) ?? { code: 'network_error', status: 0 }, cls: plan.cls })
      return result
    },
    [acctOf, client, fn, kind],
  )
  const reset = useCallback(() => setState(IDLE), [])
  return [run, state, reset]
}

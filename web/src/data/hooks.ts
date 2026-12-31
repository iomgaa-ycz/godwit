import { type Query, type QueryClient, type QueryFunctionContext, type QueryKey, useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { fetchPricing, type AdminApi, type CallDetail, type CallsQuery, type EventsQuery, type MyCallsQuery, type MyKeysQuery, type MyStatsQuery, type ReadOptions, type StatsQuery, type TeamKeysQuery } from './api'
import { useEffectiveCapabilities } from './capabilities-context'
import { capsHasFeature, capsHasPermission, type Capabilities, type CapabilitiesFeatures, type CapabilityPermission, type MyCallDetail } from './contract'
import { loadBackend, type Backend } from './backend'
import { liveNow } from './clock'
import { asFailure, failureCode, isDefinitive, isHeld, type Failure } from './errors'
import { activeHold, bindClient, peekHold, pollerFor, recoveredBy, subscribeHold } from './poll'
import { errorCode } from './pure'
import { refreshKeys } from './refresh'
import { isPermanent, isSuperseded, refreshCapabilities, sessionSnapshot, superseded, syncCapabilities } from './session'
import { planWrite, type TeamWriteKind, type WriteClass, type WriteKind } from './views/writes'

export { refreshKeys }

export async function checkKeys(client: QueryClient, keys: readonly QueryKey[]): Promise<boolean> {
  const taking = new Map<Query, number>()
  for (const queryKey of keys) for (const q of client.getQueryCache().findAll({ queryKey })) if (q.isActive()) taking.set(q, q.state.dataUpdateCount)
  await refreshKeys(client, keys)
  return taking.size > 0 && [...taking].every(([q, n]) => q.state.status === 'success' && q.state.dataUpdateCount > n)
}

export function shouldRetryQuery(failureCount: number, error: unknown): boolean {
  return !isPermanent(error) && !isSuperseded(error) && !isHeld(error) && !isDefinitive(error) && failureCode(error) !== 'ledger_not_ready' && failureCount < 3
}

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

const failedIn = new WeakMap<object, string>()
const FEATURE_CODES: ReadonlySet<string> = new Set(['ledger_unavailable', 'pricing_unavailable', 'budgets_unavailable'])

export const failedRoute = (error: unknown): string | undefined => (typeof error === 'object' && error !== null ? failedIn.get(error) : undefined)

function guarded<T>(read: (backend: Backend, options: ReadOptions) => Promise<T>) {
  return async ({ client, queryKey, signal }: QueryFunctionContext): Promise<T> => {
    const hold = activeHold()
    if (hold) throw { code: hold.code, status: 403, held: true } satisfies Failure
    try {
      const { phase } = sessionSnapshot()
      if (phase === 'faulted' || phase === 'out' || phase === 'uninitialized') throw superseded()
      return await read(await loadBackend(), { signal })
    } catch (error) {
      if (typeof error === 'object' && error !== null && !failedIn.has(error)) failedIn.set(error, String(queryKey[0]))
      if (isSuperseded(error) && !signal.aborted) client.getQueryCache().find({ queryKey, exact: true })?.cancel({ revert: true, silent: true })
      const code = failureCode(error)
      const f = asFailure(error)
      if (queryKey[0] !== 'capabilities' && (FEATURE_CODES.has(code) || (f?.status === 403 && !isPermanent(error) && !isHeld(error)))) {
        void refreshCapabilities()
      }
      throw error
    }
  }
}

function useBind(): QueryClient {
  const client = useQueryClient()
  useEffect(() => bindClient(client), [client])
  return client
}

function usePoll(key: QueryKey, ms: number | null): void {
  const client = useQueryClient()
  const id = JSON.stringify(key)
  useEffect(() => (ms === null ? undefined : pollerFor(client).start(JSON.parse(id) as QueryKey, ms)), [client, id, ms])
}

interface Opts {
  enabled?: boolean
  every?: number
}
interface RouteOpts<T> extends Opts {
  hold?: (last: T | undefined) => T | undefined
}
const FAST = 5_000
const LEDGER = 10_000
const SLOW = 60_000
const LEDGER_RETRY_MS = 10_000

interface CapReq {
  feature?: keyof CapabilitiesFeatures
  permission?: CapabilityPermission
}

function canRead(caps: Capabilities | null, req?: CapReq): boolean {
  if (!req) return true
  if (req.feature && !capsHasFeature(caps, req.feature)) return false
  if (req.permission && !capsHasPermission(caps, req.permission)) return false
  return Boolean(caps?.initialized && caps.authenticated && !caps.must_change_password)
}

export interface Read<T> {
  key: QueryKey
  staleTime: number
  ask(api: AdminApi, options: ReadOptions): Promise<T>
  req?: CapReq
}
const read = <T>(name: string, params: object | undefined, staleTime: number, ask: Read<T>['ask'], req?: CapReq): Read<T> => ({ key: keyOf(name, params), staleTime, ask, req })

const TEAM: CapReq = { feature: 'team', permission: 'team.manage' }
const TEAM_PROJECTS: CapReq = { feature: 'team', permission: 'projects.read_all' }
const TEAM_KEYS: CapReq = { feature: 'team', permission: 'keys.manage_all' }
const MY_PROJECTS: CapReq = { permission: 'projects.read_own' }
const MY_CALLS: CapReq = { feature: 'ledger', permission: 'calls.read_own' }
const MY_KEYS: CapReq = { permission: 'keys.manage_own' }
const keysParams = <T extends { include_archived?: boolean }>(q: T) => ({ ...q, include_archived: q.include_archived || undefined })

export const reads = {
  status: () => read('status', undefined, FAST, (a, o) => a.status(o), { permission: 'gateway.read' }),
  config: () => read('config', undefined, SLOW, (a, o) => a.config(o), { permission: 'gateway.read' }),
  plugins: () => read('plugins', undefined, SLOW, (a, o) => a.plugins(o), { permission: 'gateway.read' }),
  capabilities: () =>
    read('capabilities', undefined, SLOW, async (a, o) => {
      const caps = await a.capabilities(o)
      syncCapabilities(caps)
      return caps
    }),
  accounts: () => read('accounts', undefined, FAST, (a, o) => a.accounts(o), { permission: 'accounts.read_all' }),
  account: (id: string) => read('account', { id }, FAST, (a, o) => a.account(id, o), { permission: 'accounts.read_all' }),
  presets: () => read('presets', undefined, SLOW, (a, o) => a.presets(o), { permission: 'accounts.read_all' }),
  pricing: () => read('pricing', undefined, FAST, fetchPricing, { feature: 'pricing', permission: 'gateway.read' }),
  calls: (query: CallsQuery) => read('calls', query, LEDGER, (a, o) => a.calls(query, o), { feature: 'ledger', permission: 'calls.read_all' }),
  callsStats: (query: StatsQuery) => read('calls_stats', query, LEDGER, (a, o) => a.callsStats(query, o), { feature: 'ledger', permission: 'calls.read_all' }),
  events: (query: EventsQuery) => read('events', query, LEDGER, (a, o) => a.events(query, o), { feature: 'events', permission: 'accounts.read_all' }),
  myTokens: () => read('my_tokens', undefined, FAST, (a, o) => a.myTokens(o), { permission: 'auth.manage_own_tokens' }),

  teamUsers: () => read('team_users', undefined, FAST, (a, o) => a.teamUsers(o), TEAM),
  teamUser: (id: string) => read('team_user', { id }, FAST, (a, o) => a.teamUser(id, o), TEAM),
  teamGroups: () => read('team_groups', undefined, FAST, (a, o) => a.teamGroups(o), TEAM),
  teamGroup: (name: string) => read('team_group', { name }, FAST, (a, o) => a.teamGroup(name, o), TEAM),
  teamProjects: () => read('team_projects', undefined, FAST, (a, o) => a.teamProjects(o), TEAM_PROJECTS),
  teamProject: (name: string) => read('team_project', { name }, FAST, (a, o) => a.teamProject(name, o), TEAM_PROJECTS),
  teamKeys: (query: TeamKeysQuery) => read('team_keys', keysParams(query), FAST, (a, o) => a.teamKeys(query, o), TEAM_KEYS),
  teamKey: (id: string) => read('team_key', { id }, FAST, (a, o) => a.teamKey(id, o), TEAM_KEYS),
  budgets: () => read('budgets', undefined, FAST, (a, o) => a.budgets(o), { feature: 'budgets', permission: 'budgets.read_all' }),

  mySources: () => read('my_sources', undefined, FAST, (a, o) => a.mySources(o), { permission: 'sources.read_scoped' }),
  myProjects: () => read('my_projects', undefined, FAST, (a, o) => a.myProjects(o), MY_PROJECTS),
  myProject: (name: string) => read('my_project', { name }, FAST, (a, o) => a.myProject(name, o), MY_PROJECTS),
  myCalls: (query: MyCallsQuery) => read('my_calls', query, LEDGER, (a, o) => a.myCalls(query, o), MY_CALLS),
  myCallsStats: (query: MyStatsQuery) => read('my_calls_stats', query, LEDGER, (a, o) => a.myCallsStats(query, o), MY_CALLS),
  myKeys: (query: MyKeysQuery) => read('my_keys', keysParams(query), FAST, (a, o) => a.myKeys(query, o), MY_KEYS),
  myKey: (id: string) => read('my_key', { id }, FAST, (a, o) => a.myKey(id, o), MY_KEYS),
  myBudgets: () => read('my_budgets', undefined, FAST, (a, o) => a.myBudgets(o), { feature: 'budgets', permission: 'budgets.read_own' }),
}

export function readAhead(client: QueryClient, list: readonly Read<unknown>[]): void {
  const { phase, capabilities } = sessionSnapshot()
  if (phase !== 'in' || activeHold()) return
  for (const r of list) {
    if (!canRead(capabilities, r.req)) continue
    void client.prefetchQuery({ queryKey: r.key, queryFn: guarded(r.ask), staleTime: r.staleTime })
  }
}

export const keepCapabilities = (client: QueryClient, answer: Capabilities): void => void client.setQueryData(reads.capabilities().key, answer)

function maskGatedQuery<
  T,
  Q extends {
    data: T | undefined
    isError: boolean
    error: unknown
    isSuccess: boolean
    isPending: boolean
    isLoading: boolean
    isFetching: boolean
    status: string
    fetchStatus: string
  },
>(query: Q, allowed: boolean): Q {
  if (allowed) return query
  return {
    ...query,
    data: undefined,
    isError: false,
    error: null,
    isSuccess: false,
    isPending: false,
    isLoading: false,
    isFetching: false,
    status: 'pending',
    fetchStatus: 'idle',
  }
}

const GONE: ReadonlySet<string> = new Set(['account_not_found', 'not_found'])

function useRead<T>({ key: queryKey, staleTime, ask, req }: Read<T>, opts: RouteOpts<T> = {}) {
  useBind()
  const { phase, capabilities } = useEffectiveCapabilities()
  const capAllowed = canRead(capabilities, req)
  const on = (opts.enabled ?? true) && phase === 'in' && capAllowed
  const query = useQuery({ queryKey, queryFn: guarded(ask), staleTime, enabled: on, ...(opts.hold ? { placeholderData: opts.hold as never } : {}) })
  const waitingLedger = capAllowed && failureCode(query.error) === 'ledger_not_ready'
  const gone = capAllowed && GONE.has(failureCode(query.error))
  usePoll(queryKey, on && !gone ? (waitingLedger ? LEDGER_RETRY_MS : (opts.every ?? null)) : null)
  return maskGatedQuery(query, capAllowed)
}

export function useStatus(opts?: Opts) {
  const query = useRead(reads.status(), opts)
  const seenReload = useRef<string | null | undefined>(undefined)
  const reloadAt = query.data?.last_reload?.at ?? null
  useEffect(() => {
    if (query.data === undefined) return
    if (seenReload.current !== undefined && reloadAt !== null && reloadAt !== seenReload.current) {
      void refreshCapabilities()
    }
    seenReload.current = reloadAt
  }, [query.data, reloadAt])
  return query
}
export const useConfig = (opts?: Opts) => useRead(reads.config(), opts)
export const usePlugins = (opts?: Opts) => useRead(reads.plugins(), opts)
export const useAccounts = (opts?: Opts) => useRead(reads.accounts(), opts)
export const useAccount = (id: string, opts?: Opts) => useRead(reads.account(id), { ...opts, enabled: (opts?.enabled ?? true) && id !== '' })
export const usePresets = (opts?: Opts) => useRead(reads.presets(), opts)
export const usePricing = (opts?: Opts) => useRead(reads.pricing(), opts)
export const useMyTokens = (opts?: Opts) => useRead(reads.myTokens(), opts)
export const useCallList = (query: CallsQuery, opts?: Opts) => useRead(reads.calls(query), opts)
export const useCallsStats = (query: StatsQuery, opts?: Opts) => useRead(reads.callsStats(query), opts)
export const useEvents = (query: EventsQuery, opts?: Opts) => useRead(reads.events(query), opts)

const about = (name: string, opts?: Opts): Opts => ({ ...opts, enabled: (opts?.enabled ?? true) && name !== '' })

export const useTeamUsers = (opts?: Opts) => useRead(reads.teamUsers(), opts)
export const useTeamUser = (id: string, opts?: Opts) => useRead(reads.teamUser(id), about(id, opts))
export const useTeamGroups = (opts?: Opts) => useRead(reads.teamGroups(), opts)
export const useTeamGroup = (name: string, opts?: Opts) => useRead(reads.teamGroup(name), about(name, opts))
export const useTeamProjects = (opts?: Opts) => useRead(reads.teamProjects(), opts)
export const useTeamProject = (name: string, opts?: Opts) => useRead(reads.teamProject(name), about(name, opts))
export const useTeamKeys = (query: TeamKeysQuery = {}, opts?: Opts) => useRead(reads.teamKeys(query), opts)
export const useTeamKey = (id: string, opts?: Opts) => useRead(reads.teamKey(id), about(id, opts))
export const useBudgets = (opts?: Opts) => useRead(reads.budgets(), opts)

export const useMySources = (opts?: Opts) => useRead(reads.mySources(), opts)
export const useMyProjects = (opts?: Opts) => useRead(reads.myProjects(), opts)
export const useMyProject = (name: string, opts?: Opts) => useRead(reads.myProject(name), about(name, opts))
export const useMyCalls = (query: MyCallsQuery, opts?: Opts) => useRead(reads.myCalls(query), opts)
export const useMyCallsStats = (query: MyStatsQuery, opts?: Opts) => useRead(reads.myCallsStats(query), opts)
export const useMyKeys = (query: MyKeysQuery = {}, opts?: Opts) => useRead(reads.myKeys(query), opts)
export const useMyKey = (id: string, opts?: Opts) => useRead(reads.myKey(id), about(id, opts))
export const useMyBudgets = (opts?: Opts) => useRead(reads.myBudgets(), opts)

const EVENT_POLL_MS = 10_000

export function useEvent(id: string, opts?: Opts & { live?: boolean }) {
  const live = opts?.live === true
  const enabled = (opts?.enabled ?? true) && id !== ''
  const query = useRead(read('event', { id }, live ? FAST : Number.POSITIVE_INFINITY, (a, o) => a.event(id, o), { feature: 'events', permission: 'accounts.read_all' }), { ...opts, enabled })
  usePoll(keyOf('event', { id }), enabled && live && query.data?.event.ended_at === null && failureCode(query.error) !== 'event_not_found' ? EVENT_POLL_MS : null)
  return query
}

const STATS_AT_ONCE = 3
let statsActive = 0
const statsWaiting: (() => void)[] = []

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

export function useCallsStatsQueries(queries: StatsQuery[]) {
  useBind()
  const client = useQueryClient()
  const { phase, capabilities } = useEffectiveCapabilities()
  const capAllowed = canRead(capabilities, { feature: 'ledger', permission: 'calls.read_all' })
  const allowed = phase === 'in' && capAllowed
  const results = useQueries({
    queries: queries.map((q) => {
      const { key: queryKey, staleTime, ask } = reads.callsStats(q)
      const run = guarded(ask)
      return { queryKey, queryFn: (ctx: QueryFunctionContext) => inTurn(ctx.signal, () => run(ctx)), staleTime, enabled: allowed }
    }),
  })
  const waiting = JSON.stringify(
    capAllowed ? queries.filter((_, i) => failureCode(results[i]?.error) === 'ledger_not_ready').map((q) => reads.callsStats(q).key) : [],
  )
  useEffect(() => {
    const stops = (JSON.parse(waiting) as QueryKey[]).map((key) => pollerFor(client).start(key, LEDGER_RETRY_MS))
    return () => stops.forEach((stop) => stop())
  }, [client, waiting])
  return capAllowed ? results : results.map((r) => maskGatedQuery(r, false))
}

export function useHold(): { code: string } | null {
  return useSyncExternalStore(subscribeHold, peekHold)
}

type CallIdentity = Pick<CallDetail, 'id' | 'process_start' | 'ended_at'>
function useRecord<T extends CallIdentity>(name: string, id: string, process: string | undefined, ask: (api: AdminApi, ref: string, options: ReadOptions) => Promise<T>, req: CapReq, opts?: Opts) {
  const ref = process === undefined ? id : `${id}@${process}`
  const hold = (last: T | undefined) => (last?.id === id && (process === undefined || last.process_start === process) ? last : undefined)
  const query = useRead(read(name, { id, process }, LEDGER, (a, o) => ask(a, ref, o), req), { ...about(id, opts), hold })
  const inFlight = query.data !== undefined && query.data.ended_at === null
  usePoll(keyOf(name, { id, process }), inFlight && (opts?.enabled ?? true) ? 3_000 : null)
  return query
}
export const useCallDetail = (id: string, process: string | undefined, opts?: Opts) => useRecord<CallDetail>('call', id, process, (a, ref, o) => a.call(ref, o), { feature: 'ledger', permission: 'calls.read_all' }, opts)
export const useMyCall = (id: string, process: string | undefined, opts?: Opts) => useRecord<MyCallDetail>('my_call', id, process, (a, ref, o) => a.myCall(ref, o), MY_CALLS, opts)

export function useLiveNow(intervalMs = 1000): number {
  const [now, setNow] = useState(liveNow)
  useEffect(() => {
    const id = window.setInterval(() => setNow(liveNow()), intervalMs)
    return () => window.clearInterval(id)
  }, [intervalMs])
  return now
}

export interface ActionState<R> {
  pending: boolean
  result: R | null
  error: string | null
  failure: Failure | null
  cls: WriteClass | null
}
const IDLE: ActionState<never> = { pending: false, result: null, error: null, failure: null, cls: null }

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
      if (kind === 'reload' && (plan.cls === 'A' || plan.cls === 'U')) void refreshCapabilities()
      if (kind === 'team_user' && plan.cls !== 'N' && acct === sessionSnapshot().capabilities?.actor?.id) void refreshCapabilities()
      setState(failed === null ? { ...IDLE, result, cls: plan.cls } : { ...IDLE, error: errorCode(failed), failure: asFailure(failed) ?? { code: 'network_error', status: 0 }, cls: plan.cls })
      return result
    },
    [acctOf, client, fn, kind],
  )
  const reset = useCallback(() => setState(IDLE), [])
  return [run, state, reset]
}

const targetOf = (...args: unknown[]): string => {
  const [first] = args
  if (typeof first !== 'object' || first === null) return String(first ?? '')
  const o = first as Record<string, unknown>
  return String(o.id ?? o.user_id ?? o.parent_id ?? o.name ?? '')
}
export const useTeamWrite = <A extends unknown[], R>(kind: TeamWriteKind, fn: (...args: A) => Promise<R>) => useWrite(kind, targetOf as (...args: A) => string, fn)

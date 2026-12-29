import { useMemo } from 'react'
import { snapshotNow, toMyCallsQuery, toMyStatsQuery, useMyCalls, useMyCallsStats, type MyCallsStatsAnswer, type StatsBucket } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { planCalls, type Address, type Wire } from '../../data/views/calls'
import { fillBuckets, subtractRefusedBuckets } from '../../data/views/stats'
import { sameWindow } from '../../data/views/window'
import { useHasFeature, useHasPermission } from '../../runtime'

/** The numbers the gateway holds a member's keys to. */
export const MAX_ACTIVE_KEYS = 32
export const MAX_ACTIVE_CHILDREN = 16

const RUNNING_POLL = 5_000

/** Whether the user's own calls can be read at all. */
export function useOwnLedger(): boolean {
  const feature = useHasFeature('ledger')
  const permission = useHasPermission('calls.read_own')
  return feature && permission
}

/** The keys the gateway does not take from a member: an address that carries one is read as if it did not. */
const NOT_OWN = ['account', 'adapter', 'skip_reason', 'event', 'event_impact', 'while_full', 'group'] as const

export function ownAddress(address: Address): Address {
  const own: Address = { ...address }
  for (const key of NOT_OWN) delete own[key]
  return own
}

/** The refused calls of the very window an answer was counted over, so that they can be taken out of it bucket by bucket. */
export function useRefusedOf(answer: MyCallsStatsAnswer | undefined, filters: Wire, enabled = true) {
  const { period: _period, start_time: _start, end_time: _end, ...rest } = filters
  const window = answer ? sameWindow(answer.window) : null
  const wanted = enabled && rest.outcome === undefined && window !== null && (answer?.total.outcomes.refused ?? 0) > 0
  const query = useMyCallsStats(toMyStatsQuery({ ...rest, outcome: 'refused', ...window }), { enabled: wanted })
  return { wanted, query }
}

/** Everything a list of the user's own calls asks for. `address` is already free of what a member may not ask. */
export function useMyCallsPage(address: Address, enabled = true) {
  const key = JSON.stringify(address)
  const plan = useMemo(() => planCalls(JSON.parse(key) as Address, snapshotNow()), [key])
  const on = (q: Wire | null) => ({ enabled: enabled && q !== null })
  const list = useMyCalls(toMyCallsQuery(plan.list ?? {}), { ...on(plan.list), ...(plan.running ? { every: RUNNING_POLL } : {}) })
  const running = useMyCalls(toMyCallsQuery(plan.runningCount ?? {}), { ...on(plan.runningCount), every: RUNNING_POLL })
  const tiles = useMyCallsStats(toMyStatsQuery(plan.tiles ?? {}), on(plan.tiles))
  const chart = useMyCallsStats(toMyStatsQuery(plan.chart ?? {}), on(plan.chart))
  const refused = useRefusedOf(chart.data, plan.chart ?? {}, enabled && plan.chart !== null)
  return { plan, list, running, tiles, chart, refused }
}

/** The buckets of every group whose key is this model, whatever its case, over the whole window. */
function bucketsOf(answer: MyCallsStatsAnswer, model: string): StatsBucket[] {
  const at = new Map<string, StatsBucket>()
  for (const g of answer.groups ?? []) {
    if (g.key === null || modelKey(g.key) !== model) continue
    for (const b of g.buckets) {
      const was = at.get(b.from)
      at.set(b.from, was ? { ...b, calls: was.calls + b.calls, segments: { ...b.segments, not_recovered: was.segments.not_recovered + b.segments.not_recovered } } : b)
    }
  }
  return fillBuckets(answer.window, answer.bucket_ms, [...at.values()])
}

export interface OwnLoad {
  window: MyCallsStatsAnswer['window']
  bucket_ms: number
  /** The buckets of one model, refused calls left out; null while those are not read. */
  of: (model: string) => StatsBucket[] | null
}

/** The user's calls of the last 24 hours by model, for the strips of the models; null while they are not read. */
export function useOwnLoad(enabled: boolean): { load: OwnLoad | null; query: ReturnType<typeof useMyCallsStats> } {
  const filters: Wire = { dimension: 'model', period: 'last:24h' }
  const query = useMyCallsStats(toMyStatsQuery(filters), { enabled })
  const refused = useRefusedOf(query.data, filters, enabled)
  const answer = query.data
  const out = refused.query.data
  const load = useMemo<OwnLoad | null>(() => {
    if (!answer) return null
    return {
      window: answer.window,
      bucket_ms: answer.bucket_ms,
      of: (model) => (refused.wanted && !out ? null : subtractRefusedBuckets(bucketsOf(answer, model), out ? bucketsOf(out, model) : undefined)),
    }
  }, [answer, out, refused.wanted])
  return { load, query }
}

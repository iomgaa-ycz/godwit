import { useMemo } from 'react'
import { snapshotNow, toMyCallsQuery, toMyStatsQuery, useMyCalls, useMyCallsStats, type CountBucket, type MyCallsStatsAnswer } from '../../data'
import { modelKey } from '../../data/views/accounts'
import { planCalls, type Address, type Wire } from '../../data/views/calls'
import { fillBuckets, subtractRefusedBuckets } from '../../data/views/stats'
import { sameWindow } from '../../data/views/window'
import { useHasFeature, useHasPermission } from '../../runtime'

export const MAX_ACTIVE_KEYS = 32
export const MAX_ACTIVE_CHILDREN = 16

const RUNNING_POLL = 5_000

export function useOwnLedger(): boolean {
  const feature = useHasFeature('ledger')
  const permission = useHasPermission('calls.read_own')
  return feature && permission
}

const NOT_OWN = ['account', 'adapter', 'skip_reason', 'event', 'event_impact', 'while_full', 'group', 'pricing_status'] as const

export function ownAddress(address: Address): Address {
  const own: Address = { ...address }
  for (const key of NOT_OWN) delete own[key]
  if (own.sort_by === 'cost') delete own.sort_by
  return own
}

export function useRefusedOf(answer: MyCallsStatsAnswer | undefined, filters: Wire, enabled = true) {
  const { period: _period, start_time: _start, end_time: _end, ...rest } = filters
  const window = answer ? sameWindow(answer.window) : null
  const wanted = enabled && rest.outcome === undefined && window !== null && (answer?.total.outcomes.refused ?? 0) > 0
  const query = useMyCallsStats(toMyStatsQuery({ ...rest, outcome: 'refused', ...window }), { enabled: wanted })
  return { wanted, query }
}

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

function bucketsOf(answer: MyCallsStatsAnswer, model: string): CountBucket[] {
  const at = new Map<string, CountBucket>()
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
  of: (model: string) => CountBucket[] | null
}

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

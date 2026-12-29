import type { CallsStatsView, CallsWindow, StatsBucket, StatsGroup, Status } from '../contract'
import { fillBuckets } from './stats'
import { emptyWindow } from './window'

export interface ProjectRow {
  name: string | null
  calls: number
  segments: StatsGroup['segments']
  blocked_failures: number
  refused: number
  buckets: StatsBucket[]
  usage: StatsGroup['usage']
  last_call_at: string | null
  running: boolean | null
}

export function projectRows(stats: CallsStatsView, running: readonly string[] | null, configured: readonly string[] = []): ProjectRow[] {
  const rows: ProjectRow[] = []
  for (const g of stats.groups ?? []) {
    const refused = g.outcomes.refused ?? 0
    const name = g.key === 'none' || g.key === null ? null : g.key
    if (refused > 0 && refused === g.calls && (name === null || !configured.includes(name))) continue
    rows.push({ name, calls: g.calls, segments: g.segments, blocked_failures: g.blocked_failures, refused, buckets: fillBuckets(stats.window, stats.bucket_ms, g.buckets), usage: g.usage, last_call_at: g.last_call_at, running: g.key === 'none' || g.key === null || running === null ? null : running.includes(g.key) })
  }
  const without = (name: string, runs: boolean | null): ProjectRow => ({ name, calls: 0, segments: { first_try: 0, recovered: 0, not_recovered: 0, other: 0, undetermined: 0 }, blocked_failures: 0, refused: 0, buckets: fillBuckets(stats.window, stats.bucket_ms, []), usage: {}, last_call_at: null, running: runs })
  for (const name of running ?? []) if (!rows.some((r) => r.name === name)) rows.push(without(name, true))
  for (const name of emptyWindow(stats.window) ? [] : configured) if (!rows.some((r) => r.name === name)) rows.push(without(name, running === null ? null : false))
  return rows.sort((a, b) => b.calls - a.calls || (a.name ?? '').localeCompare(b.name ?? '', 'en'))
}

export function foldProjects(rows: readonly ProjectRow[], max = 10): { shown: ProjectRow[]; hidden: number; lossy: number } {
  const shown = rows.filter((r, i) => i < max || r.running === true)
  const hidden = rows.filter((r) => !shown.includes(r))
  return { shown, hidden: hidden.length, lossy: hidden.filter((r) => r.segments.not_recovered > 0).length }
}

export interface Now {
  callable: number
  total: number
  inFlight: number
  queued: number
  needsPerson: number
  withoutCallable: number
}

export const nowOf = (s: Status): Now => ({ callable: s.accounts.callable, total: s.accounts.total, inFlight: s.in_flight, queued: s.queued, needsPerson: s.accounts.needs_person.length, withoutCallable: s.models_without_callable.length })

export const refusedKeys = (stats: CallsStatsView): (StatsGroup & Pick<CallsWindow, 'period'>)[] =>
  (stats.groups ?? []).filter((g) => g.calls > 0).map((g) => ({ ...g, period: stats.window.period })).sort((a, b) => b.calls - a.calls || (a.key ?? '').localeCompare(b.key ?? '', 'en'))

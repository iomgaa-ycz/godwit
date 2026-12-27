// The home page's numbers: the project table from the project statistics and
// the running projects, and the "now" line from the status answer.

import type { CallsStatsView, CallsWindow, StatsBucket, StatsGroup, Status } from '../contract'
import { fillBuckets } from './stats'
import { emptyWindow } from './window'

export interface ProjectRow {
  /** The project's name; null is the group of calls that named none. */
  name: string | null
  calls: number
  segments: StatsGroup['segments']
  /** Failed attempts of the calls that still got an answer. */
  blocked_failures: number
  /** Refused calls in this group (they are counted in `calls`). */
  refused: number
  /** Every bucket of the window, those without calls included. */
  buckets: StatsBucket[]
  /** What the project's calls used, per measure as the gateway sums them; empty for a project without calls. */
  usage: StatsGroup['usage']
  /** When its latest call of the window ended; null without calls. */
  last_call_at: string | null
  /** Running now; unknown (null) for the no-project group, which `running_projects` never lists, and for every row while the status is not read. */
  running: boolean | null
}

/** The table: every project with calls in the window, plus the ones running now with none, plus the ones the configuration names with none unless the window has no ledger; a group made only of refusals stays out unless the configuration names it, and then it is listed with its own counts. `running` is null while the status is not read: the rows come from the statistics alone and say nothing of running. */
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

/**
 * The rows the table opens with: the first `max`, and every running project
 * wherever it stands, since what runs now is never folded away. `hidden`
 * counts the rest, `lossy` those of them with calls that were not recovered.
 */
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

/** The keys whose calls were refused, most first, each with the period it was counted over; the null one stands for calls no key could be identified for. */
export const refusedKeys = (stats: CallsStatsView): (StatsGroup & Pick<CallsWindow, 'period'>)[] =>
  (stats.groups ?? []).filter((g) => g.calls > 0).map((g) => ({ ...g, period: stats.window.period })).sort((a, b) => b.calls - a.calls || (a.key ?? '').localeCompare(b.key ?? '', 'en'))

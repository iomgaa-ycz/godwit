// What the call detail page says about one call: the last upstream error, why
// it stopped, what was left out, and the rows of its timeline. Nothing here is
// guessed: a value the record does not give stays unknown.

import type { CallDetail } from '../api'
import type { CallAttemptRecord, CallPathItem, CallSummaries } from '../contract'

/** The error of the attempt with the highest sequence number, only when that attempt really got one from the upstream. */
export function lastUpstreamError(d: Pick<CallDetail, 'attempt_records'>): string | null {
  const records = d.attempt_records ?? []
  let last: CallAttemptRecord | undefined
  for (const r of records) if (last === undefined || r.seq > last.seq) last = r
  if (last === undefined || last.end === 'internal_error' || last.error === null || last.error === '') return null
  return last.error
}

export type Deadline =
  | { kind: 'seconds'; seconds: number; source: string | null }
  | { kind: 'none_by_policy' }
  | { kind: 'none_by_project' }
  | { kind: 'header_without_seconds' }
  | { kind: 'kind_default' }
  | { kind: 'unrecorded' }

/** The six ways a record can speak of its deadline; no default is ever written in. */
export function deadlineOf(d: Pick<CallDetail, 'deadline_s' | 'deadline_source'>): Deadline {
  if (d.deadline_s !== null && d.deadline_s > 0) return { kind: 'seconds', seconds: d.deadline_s, source: d.deadline_source }
  if (d.deadline_source === 'policy') return { kind: 'none_by_policy' }
  if (d.deadline_source === 'project') return { kind: 'none_by_project' }
  if (d.deadline_source === 'header') return { kind: 'header_without_seconds' }
  if (d.deadline_source === 'kind') return { kind: 'kind_default' }
  return { kind: 'unrecorded' }
}

export interface Omitted {
  attempts: number
  waits: number
  skips: number
}

/** What the record kept no detail for, or null when nothing is left out. */
export function omittedOf(d: Pick<CallDetail, 'omitted_attempts' | 'omitted_waits' | 'omitted_skips'>): Omitted | null {
  const o = { attempts: d.omitted_attempts ?? 0, waits: d.omitted_waits ?? 0, skips: d.omitted_skips ?? 0 }
  return o.attempts + o.waits + o.skips > 0 ? o : null
}

type AttemptItem = Extract<CallPathItem, { kind: 'attempt' }>

/** An attempt the record marks as failed: the kernel gives a category exactly when the attempt's verdict carried a failure, and the marks only with that failure. */
export const isFailedAttempt = (a: AttemptItem): boolean => a.category !== null || a.marks.length > 0

/**
 * Where the last failure of a call that was not recovered stands in its path, or -1 when the record cannot say: the call was recovered, has no detail, or leaves out attempts while its last kept attempt did not fail (the last failure may be among the left out ones). The kernel always keeps the call's last attempt.
 */
export function lastFailureIndex(d: Pick<CallDetail, 'segment' | 'attempt_path' | 'omitted_attempts'>): number {
  const path = d.attempt_path ?? []
  if (d.segment !== 'not_recovered') return -1
  const last = path.findLastIndex((x) => x.kind === 'attempt')
  if (last < 0) return -1
  if (isFailedAttempt(path[last] as AttemptItem)) return last
  return d.omitted_attempts !== 0 ? -1 : path.findLastIndex((x) => x.kind === 'attempt' && isFailedAttempt(x))
}

/** The word for why an attempt failed: a mark that says more than the category, else the category. */
export function failureWord(f: Pick<AttemptItem, 'category' | 'marks'>): string | null {
  if (f.marks.includes('pushback')) return 'pushback_429'
  if (f.marks.includes('unreached')) return 'unreached'
  if (f.marks.includes('empty_reply')) return 'empty_reply'
  return f.category
}

/** A wait of a project, admission or request rate is a place in line; every other stage is waiting on the upstream or a timer. */
export const isQueueWait = (stage: string): boolean => stage === 'admission' || stage === 'rpm' || stage === 'project'

/** Calls still running have no end and no result. */
export const isRunning = (d: Pick<CallDetail, 'ended_at'>): boolean => d.ended_at === null

export const PROCESS_NINE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{9}Z$/
export const CALL_ID = /^[0-9]{1,32}$/

export type Reference = { ok: true; id: string; process?: string } | { ok: false }

/** A pasted call reference: `<id>` or `<id>@<process start in nine digits>`. */
export function parseReference(text: string): Reference {
  const [id, process, ...more] = text.trim().split('@')
  if (more.length > 0 || !CALL_ID.test(id)) return { ok: false }
  if (process === undefined) return { ok: true, id }
  return PROCESS_NINE.test(process) ? { ok: true, id, process } : { ok: false }
}

export interface Brief {
  attempts: number
  groups: number
  watchdog: number
  waits: number
  waitMs: number
  skips: number
}

const NS_PER_MS = 1_000_000

/** What the record's own tallies say about the parts it left out, counted whole: the kept buckets and what overflowed them. */
export function briefOf(s: CallSummaries): Brief {
  const sum = (xs: readonly { count: number }[]): number => xs.reduce((n, x) => n + x.count, 0)
  const stages = s.waits.overflow.stages
  return {
    attempts: sum(s.attempts.buckets) + s.attempts.overflow.count,
    groups: s.attempts.buckets.length,
    watchdog: s.attempts.watchdog.length + s.attempts.watchdog_overflow,
    waits: sum(s.waits.buckets) + sum(stages),
    waitMs: Math.round((s.waits.buckets.reduce((n, b) => n + b.total_ns, 0) + stages.reduce((n, b) => n + b.total_ns, 0)) / NS_PER_MS),
    skips: sum(s.skips.buckets) + s.skips.overflow.count,
  }
}

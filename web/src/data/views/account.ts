// The account detail page, composed from the contract's answers: what the
// discovery block says, what the file tab shows, what the window of the page is.

import type { AccountDetailView, CallsWindow, Discovery, EventsQuery, OpenObject, StatsGroup } from '../contract'
import { failureWord } from './call'
import { EVENT_KINDS_ON_BAND } from './events'

export type DiscoveryView =
  | { kind: 'unsupported' }
  | { kind: 'never' }
  | { kind: 'listed'; models: string[]; fetchedAt: string | null; lastError: Discovery['last_error']; lastStatus: number | null }
  | { kind: 'failed'; lastError: NonNullable<Discovery['last_error']>; lastStatus: number | null }

/** The three states of discovery, told apart: a good list (possibly with a later failure), only a failure, nothing fetched yet; `null` is an account that cannot list its models at all. */
export function discoveryView(d: Discovery | null): DiscoveryView {
  if (d === null) return { kind: 'unsupported' }
  if (d.models !== null) return { kind: 'listed', models: d.models, fetchedAt: d.fetched_at, lastError: d.last_error, lastStatus: d.last_error_status }
  if (d.last_error !== null) return { kind: 'failed', lastError: d.last_error, lastStatus: d.last_error_status }
  return { kind: 'never' }
}

export type SettingsView = { kind: 'none' } | { kind: 'empty' } | { kind: 'bad' } | { kind: 'keys'; settings: OpenObject }

/** `settings` is absent or null, `{}`, or an object; anything else is shown as a defect. */
export function settingsView(file: AccountDetailView['file']): SettingsView {
  if (file === null) return { kind: 'none' }
  const s = file.settings
  if (s === undefined || s === null) return { kind: 'none' }
  if (typeof s !== 'object' || Array.isArray(s)) return { kind: 'bad' }
  return Object.keys(s).length === 0 ? { kind: 'empty' } : { kind: 'keys', settings: s }
}

/** The file as the tab shows it: credential and proxy never. */
export function shownFile(file: NonNullable<AccountDetailView['file']>): OpenObject {
  const out: OpenObject = {}
  for (const [k, v] of Object.entries(file)) if (k !== 'credential' && k !== 'proxy') out[k] = v
  return out
}

/** The file may be read and edited only while the gateway reports it as `current` or `changed`. */
export const fileEditable = (status: AccountDetailView['file_status']): boolean => status === 'current' || status === 'changed'

const WATCHDOG = ['first_event_wait', 'event_gap_wait'] as const

export function watchdogOf(file: AccountDetailView['file']): { key: (typeof WATCHDOG)[number]; seconds: number | null }[] {
  return WATCHDOG.map((key) => {
    const v: unknown = file?.[key]
    return { key, seconds: typeof v === 'number' ? v : null }
  })
}

/** Both ends of a window are nine-digit instants: the window is empty when the start is not before the end. */
export const emptyWindow = (w: Pick<CallsWindow, 'from' | 'to'>): boolean => w.from >= w.to

export interface Attempts {
  attempts: number
  failed: number
}

/** The attempts attributed to an account in a `dimension=account` answer; undefined when the answer has no group for it. */
export function attemptsOf(groups: readonly StatsGroup[] | undefined, id: string): Attempts | undefined {
  const g = groups?.find((x) => x.key === id)
  return g ? { attempts: g.attempts, failed: g.failed_attempts } : undefined
}

/** What a stats answer covers: nothing at all (no ledger for the span), only the part the ledger still keeps (`from` is the real start, not the one asked for), or the whole span. */
export type Cover = { kind: 'empty' } | { kind: 'clipped'; from: string } | { kind: 'full' }
export const coverOf = (w: Pick<CallsWindow, 'from' | 'to' | 'clipped'>): Cover => (emptyWindow(w) ? { kind: 'empty' } : w.clipped ? { kind: 'clipped', from: w.from } : { kind: 'full' })

/** The question behind an account's 24 hours: the calls of every account, by the hour. The list and an account's page ask the same one. */
export const DAY_BY_ACCOUNT = { dimension: 'account', period: 'last:24h' } as const
export const DAY_BY_MODEL = { dimension: 'model', period: 'last:24h' } as const
/** The question behind the troubles on a strip: the pool's events of the same 24 hours, of every account or of one. */
export const dayEvents = (account?: string): EventsQuery => ({ account, kind: EVENT_KINDS_ON_BAND.join(','), period: 'last:24h', limit: 500 })

export const FIRST_PROJECTS = 10

/** The projects of a `dimension=project` answer that are named, busiest first (ties by name): the first ten are the ones listed, not the first ten by name. */
export const rankProjects = (groups: readonly StatsGroup[] | undefined): StatsGroup[] =>
  (groups ?? []).filter((g) => g.key !== null).sort((a, b) => b.calls - a.calls || (a.key ?? '').localeCompare(b.key ?? ''))

export interface AccountFailure {
  status: number | null
  /** Why, in the same word the call's own page uses: a 429 is a rate limit, not just transient. */
  word: string | null
}

type Reason = Parameters<typeof failureWord>[0]

interface WithPath {
  last_failure: ({ account: string | null; status: number | null } & Reason) | null
  attempt_path: readonly ({ kind: string; account?: string | null; status?: number | null } & Partial<Reason>)[] | null
}

const failureOf = (f: { status?: number | null } & Partial<Reason>): AccountFailure => ({ status: f.status ?? null, word: failureWord({ category: f.category ?? null, marks: f.marks ?? [] }) })

/** What went wrong on this account in one call: the call's last failure if it was on this account, else the account's own latest failed attempt in the path. */
export function failureOn(row: WithPath, id: string): AccountFailure | null {
  const last = row.last_failure
  if (last !== null && last.account === id) return failureOf(last)
  const hit = (row.attempt_path ?? []).findLast((p) => p.kind === 'attempt' && p.account === id && (p.category ?? null) !== null) ?? last
  return hit ? failureOf(hit) : null
}

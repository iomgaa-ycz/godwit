import type { AccountDetailView, CallsWindow, Discovery, EventsQuery, OpenObject, StatsGroup } from '../contract'
import { failureWord } from './call'
import { EVENT_KINDS_ON_BAND } from './events'

export type DiscoveryView =
  | { kind: 'unsupported' }
  | { kind: 'never' }
  | { kind: 'listed'; models: string[]; fetchedAt: string | null; lastError: Discovery['last_error']; lastStatus: number | null }
  | { kind: 'failed'; lastError: NonNullable<Discovery['last_error']>; lastStatus: number | null }

export function discoveryView(d: Discovery | null): DiscoveryView {
  if (d === null) return { kind: 'unsupported' }
  if (d.models !== null) return { kind: 'listed', models: d.models, fetchedAt: d.fetched_at, lastError: d.last_error, lastStatus: d.last_error_status }
  if (d.last_error !== null) return { kind: 'failed', lastError: d.last_error, lastStatus: d.last_error_status }
  return { kind: 'never' }
}

export type SettingsView = { kind: 'none' } | { kind: 'empty' } | { kind: 'bad' } | { kind: 'keys'; settings: OpenObject }

export function settingsView(file: AccountDetailView['file']): SettingsView {
  if (file === null) return { kind: 'none' }
  const s = file.settings
  if (s === undefined || s === null) return { kind: 'none' }
  if (typeof s !== 'object' || Array.isArray(s)) return { kind: 'bad' }
  return Object.keys(s).length === 0 ? { kind: 'empty' } : { kind: 'keys', settings: s }
}

export function shownFile(file: NonNullable<AccountDetailView['file']>): OpenObject {
  const out: OpenObject = {}
  for (const [k, v] of Object.entries(file)) if (k !== 'credential' && k !== 'proxy') out[k] = v
  return out
}

export const fileEditable = (status: AccountDetailView['file_status']): boolean => status === 'current' || status === 'changed'

const WATCHDOG = ['first_event_wait', 'event_gap_wait'] as const

export function watchdogOf(file: AccountDetailView['file']): { key: (typeof WATCHDOG)[number]; seconds: number | null }[] {
  return WATCHDOG.map((key) => {
    const v: unknown = file?.[key]
    return { key, seconds: typeof v === 'number' ? v : null }
  })
}

export const emptyWindow = (w: Pick<CallsWindow, 'from' | 'to'>): boolean => w.from >= w.to

export interface Attempts {
  attempts: number
  failed: number
}

export function attemptsOf(groups: readonly StatsGroup[] | undefined, id: string): Attempts | undefined {
  const g = groups?.find((x) => x.key === id)
  return g ? { attempts: g.attempts, failed: g.failed_attempts } : undefined
}

export type Cover = { kind: 'empty' } | { kind: 'clipped'; from: string } | { kind: 'full' }
export const coverOf = (w: Pick<CallsWindow, 'from' | 'to' | 'clipped'>): Cover => (emptyWindow(w) ? { kind: 'empty' } : w.clipped ? { kind: 'clipped', from: w.from } : { kind: 'full' })

export const DAY_BY_ACCOUNT = { dimension: 'account', period: 'last:24h' } as const
export const DAY_BY_MODEL = { dimension: 'model', period: 'last:24h' } as const
export const dayEvents = (account?: string): EventsQuery => ({ account, kind: EVENT_KINDS_ON_BAND.join(','), period: 'last:24h', limit: 500 })

export const FIRST_PROJECTS = 10

export const rankProjects = (groups: readonly StatsGroup[] | undefined): StatsGroup[] =>
  (groups ?? []).filter((g) => g.key !== null).sort((a, b) => b.calls - a.calls || (a.key ?? '').localeCompare(b.key ?? ''))

export interface AccountFailure {
  status: number | null
  word: string | null
}

type Reason = Parameters<typeof failureWord>[0]

interface WithPath {
  last_failure: ({ account: string | null; status: number | null } & Reason) | null
  attempt_path: readonly ({ kind: string; account?: string | null; status?: number | null } & Partial<Reason>)[] | null
}

const failureOf = (f: { status?: number | null } & Partial<Reason>): AccountFailure => ({ status: f.status ?? null, word: failureWord({ category: f.category ?? null, marks: f.marks ?? [] }) })

export function failureOn(row: WithPath, id: string): AccountFailure | null {
  const last = row.last_failure
  if (last !== null && last.account === id) return failureOf(last)
  const hit = (row.attempt_path ?? []).findLast((p) => p.kind === 'attempt' && p.account === id && (p.category ?? null) !== null) ?? last
  return hit ? failureOf(hit) : null
}

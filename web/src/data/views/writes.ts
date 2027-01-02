import type { QueryKey } from '@tanstack/react-query'
import { asFailure, type Failure } from '../errors'

export type WriteClass = 'A' | 'N' | 'V' | 'U'
export type WriteKind = 'create' | 'update' | 'delete' | 'refresh' | 'clear' | 'restore' | 'reset_breaker' | 'reload' | 'my_token' | 'pricing' | TeamWriteKind
export type TeamWriteKind = 'team_user' | 'team_group' | 'team_project' | 'team_key' | 'my_key' | 'budget'

export interface WritePlan {
  cls: WriteClass
  refresh: QueryKey[]
  remove: QueryKey[]
}

export const accountKey = (id: string): QueryKey => ['account', { id }]
const ACCOUNTS: QueryKey = ['accounts']
export const POOL: QueryKey[] = [['status'], ['events']]
const MY_TOKENS: QueryKey = ['my_tokens']
const PROJECTS: QueryKey[] = [['team_projects'], ['team_project'], ['my_projects'], ['my_project']]
const KEYS: QueryKey[] = [['team_keys'], ['team_key'], ['my_keys'], ['my_key']]
const BUDGETS: QueryKey[] = [['budgets'], ['my_budgets']]
const PRICING: QueryKey[] = [['pricing'], ...BUDGETS]
const USERS: QueryKey[] = [['team_users'], ['team_user'], ['team_groups'], ['team_group']]
const RELOAD_KEYS: QueryKey[] = [['capabilities'], ['config'], ['plugins'], ['presets'], ['pricing'], ...POOL, ACCOUNTS, ['account'], ...PROJECTS, ['my_sources'], ...BUDGETS]
const TEAM_KEYS: Record<TeamWriteKind, QueryKey[]> = {
  team_user: [...USERS, ...PROJECTS, ...KEYS, ['my_sources'], ...BUDGETS],
  team_group: [...USERS, ...PROJECTS, ...KEYS, ['my_sources'], ...BUDGETS],
  team_project: [...PROJECTS, ['team_users'], ['team_user'], ...KEYS, ['config'], ...BUDGETS],
  team_key: [...KEYS, ['config'], ...BUDGETS],
  my_key: [...KEYS, ...BUDGETS],
  budget: BUDGETS,
}
const isTeamWrite = (kind: WriteKind): kind is TeamWriteKind => Object.hasOwn(TEAM_KEYS, kind)
const touched = (acct: string): QueryKey[] => [ACCOUNTS, accountKey(acct), ...POOL]

const UNKNOWN_CODES = new Set(['network_error', 'bad_answer', 'reload_unavailable', 'reload_timeout'])

export const isUnknownResult = (f: Failure | null): boolean => f !== null && (f.status === 0 || UNKNOWN_CODES.has(f.code) || (f.status >= 500 && f.code.startsWith('http_')))

const FILE_CODES = new Set(['invalid_account', 'unknown_preset', 'adapter_unavailable', 'bad_request'])
const NO_CHANGE = new Set(['template_account', 'discovery_unsupported', 'restore_unsupported', 'discovery_unavailable', 'restore_unavailable'])

function ofFile(kind: 'create' | 'update', acct: string, f: Failure | null): WritePlan {
  const all = touched(acct)
  if (!f) return { cls: 'A', refresh: all, remove: [] }
  if (FILE_CODES.has(f.code)) return { cls: 'N', refresh: [], remove: [] }
  if (kind === 'create' && f.code === 'account_exists') return { cls: 'N', refresh: [ACCOUNTS], remove: [] }
  if (kind === 'update' && f.code === 'account_not_found') return { cls: 'N', refresh: [ACCOUNTS], remove: [accountKey(acct)] }
  if (f.code === 'account_changed') return { cls: 'N', refresh: [ACCOUNTS, accountKey(acct)], remove: [] }
  if (f.code === 'account_refused' || f.status >= 500) return { cls: isUnknownResult(f) ? 'U' : 'V', refresh: all, remove: [] }
  if (isUnknownResult(f)) return { cls: 'U', refresh: all, remove: [] }
  return { cls: 'N', refresh: [], remove: [] }
}

function ofDelete(acct: string, f: Failure | null): WritePlan {
  const all = touched(acct)
  if (!f || f.code === 'account_not_found') return { cls: f ? 'N' : 'A', refresh: [ACCOUNTS, ...POOL], remove: [accountKey(acct)] }
  if (f.code === 'account_changed') return { cls: 'N', refresh: all, remove: [] }
  if (f.code === 'account_refused') return { cls: 'V', refresh: all, remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: isUnknownResult(f) ? 'U' : 'V', refresh: all, remove: [] }
  return { cls: 'N', refresh: [], remove: [] }
}

function ofAction(acct: string, f: Failure | null): WritePlan {
  const all = touched(acct)
  if (!f) return { cls: 'A', refresh: all, remove: [] }
  if (f.code === 'account_not_found') return { cls: 'N', refresh: [ACCOUNTS], remove: [accountKey(acct)] }
  if (NO_CHANGE.has(f.code)) return { cls: 'N', refresh: [], remove: [] }
  if (f.code === 'generation_changed') return { cls: 'N', refresh: all, remove: [] }
  if (f.code === 'discovery_in_progress' || f.code === 'restore_in_progress') return { cls: 'N', refresh: [ACCOUNTS, accountKey(acct)], remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: 'U', refresh: all, remove: [] }
  return { cls: 'N', refresh: [], remove: [] }
}

function ofMyToken(f: Failure | null): WritePlan {
  if (!f) return { cls: 'A', refresh: [MY_TOKENS], remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: 'U', refresh: [MY_TOKENS], remove: [] }
  return { cls: 'N', refresh: f.status === 404 ? [MY_TOKENS] : [], remove: [] }
}

const NOTHING_DONE = new Set(['auth_busy', 'budgets_unavailable', 'pricing_unavailable'])

function ofTarget(all: QueryKey[], f: Failure | null): WritePlan {
  if (!f) return { cls: 'A', refresh: all, remove: [] }
  if (NOTHING_DONE.has(f.code)) return { cls: 'N', refresh: [], remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: 'U', refresh: all, remove: [] }
  return { cls: 'N', refresh: f.status === 404 || f.status === 409 ? all : [], remove: [] }
}

export function planWrite(kind: WriteKind, acct: string, error: unknown): WritePlan {
  const f = error === null ? null : (asFailure(error) ?? { code: 'network_error', status: 0 })
  if (kind === 'create' || kind === 'update') return ofFile(kind, acct, f)
  if (kind === 'delete') return ofDelete(acct, f)
  if (kind === 'reload') {
    if (!f || isUnknownResult(f)) return { cls: f ? 'U' : 'A', refresh: RELOAD_KEYS, remove: [] }
    return { cls: 'N', refresh: [], remove: [] }
  }
  if (kind === 'my_token') return ofMyToken(f)
  if (kind === 'pricing') return ofTarget(PRICING, f)
  if (isTeamWrite(kind)) return ofTarget(TEAM_KEYS[kind], f)
  return ofAction(acct, f)
}

export function planLogin(status: string, error: string | undefined, acct: string): WritePlan {
  const all = touched(acct)
  if (status === 'done') return { cls: 'A', refresh: all, remove: [] }
  if (status !== 'failed') return { cls: 'N', refresh: [], remove: [] }
  if (error === 'account_exists') return { cls: 'N', refresh: [ACCOUNTS], remove: [] }
  if (error === 'write_uncertain' || error === 'account_write_failed' || error === 'account_changed' || error === 'account_refused' || error === 'internal_error') {
    return { cls: 'V', refresh: all, remove: [] }
  }
  return { cls: 'N', refresh: [], remove: [] }
}

export const planStart = (error: unknown): WritePlan => ({ cls: 'N', refresh: ['account_exists', 'account_not_found'].includes(asFailure(error)?.code ?? '') ? [ACCOUNTS] : [], remove: [] })

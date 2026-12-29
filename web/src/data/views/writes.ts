// What a finished write does to the cache, and how the page words it. The
// table is the invalidation matrix: the class of the answer (applied, not
// changed, to check, unknown) and the keys it marks stale or removes.

import type { QueryKey } from '@tanstack/react-query'
import { asFailure, type Failure } from '../errors'

/** A applied · N not changed · V to check · U unknown. */
export type WriteClass = 'A' | 'N' | 'V' | 'U'
export type WriteKind = 'create' | 'update' | 'delete' | 'refresh' | 'clear' | 'restore' | 'reload' | 'my_token' | TeamWriteKind
/** A write on the team's users, groups, projects or keys, or on the signed-in user's own keys. */
export type TeamWriteKind = 'team_user' | 'team_group' | 'team_project' | 'team_key' | 'my_key'

export interface WritePlan {
  cls: WriteClass
  refresh: QueryKey[]
  remove: QueryKey[]
}

export const accountKey = (id: string): QueryKey => ['account', { id }]
const ACCOUNTS: QueryKey = ['accounts']
/** The pool's state: in every write plan the status counts and the events its status bands are drawn from go stale together. */
export const POOL: QueryKey[] = [['status'], ['events']]
const MY_TOKENS: QueryKey = ['my_tokens']
/** The projects as the team lists them and as a member sees them: the configuration names some of them. */
const PROJECTS: QueryKey[] = [['team_projects'], ['team_project'], ['my_projects'], ['my_project']]
const KEYS: QueryKey[] = [['team_keys'], ['team_key'], ['my_keys'], ['my_key']]
const USERS: QueryKey[] = [['team_users'], ['team_user'], ['team_groups'], ['team_group']]
const RELOAD_KEYS: QueryKey[] = [['capabilities'], ['config'], ['plugins'], ['presets'], ...POOL, ACCOUNTS, ['account'], ...PROJECTS, ['my_sources']]
/**
 * What each team write can change. A user's or a group's access decides which
 * sources, projects and keys that user has left; a project's settings and
 * members show in the configuration and on the keys bound to it.
 */
const TEAM_KEYS: Record<TeamWriteKind, QueryKey[]> = {
  team_user: [...USERS, ...PROJECTS, ...KEYS, ['my_sources']],
  team_group: [...USERS, ...PROJECTS, ...KEYS, ['my_sources']],
  team_project: [...PROJECTS, ['team_users'], ['team_user'], ...KEYS, ['config']],
  team_key: [...KEYS, ['config']],
  my_key: [...KEYS],
}
const isTeamWrite = (kind: WriteKind): kind is TeamWriteKind => Object.hasOwn(TEAM_KEYS, kind)
/** What a write on one account can change: the list, that account, and the pool. */
const touched = (acct: string): QueryKey[] => [ACCOUNTS, accountKey(acct), ...POOL]

const UNKNOWN_CODES = new Set(['network_error', 'bad_answer', 'reload_unavailable', 'reload_timeout'])

/** The answer was never a complete one, or the file landed and the reload outcome is not known. A 5xx that is not the gateway's JSON (a proxy page, a cut body) says nothing about what the gateway did. */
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

/** A user's own token: a refusal changes nothing, and any answer that leaves open what happened reads the list again. */
function ofMyToken(f: Failure | null): WritePlan {
  if (!f) return { cls: 'A', refresh: [MY_TOKENS], remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: 'U', refresh: [MY_TOKENS], remove: [] }
  return { cls: 'N', refresh: f.status === 404 ? [MY_TOKENS] : [], remove: [] }
}

/** A team write: a 404 or a 409 says the lists are out of date, any other refusal changes nothing, and an answer that leaves open what happened reads them again. */
function ofTeam(kind: TeamWriteKind, f: Failure | null): WritePlan {
  const all = TEAM_KEYS[kind]
  if (!f) return { cls: 'A', refresh: all, remove: [] }
  if (f.code === 'auth_busy') return { cls: 'N', refresh: [], remove: [] }
  if (f.status >= 500 || isUnknownResult(f)) return { cls: 'U', refresh: all, remove: [] }
  return { cls: 'N', refresh: f.status === 404 || f.status === 409 ? all : [], remove: [] }
}

/** The plan for one write's outcome; `failure` is null for an applied answer. */
export function planWrite(kind: WriteKind, acct: string, error: unknown): WritePlan {
  const f = error === null ? null : (asFailure(error) ?? { code: 'network_error', status: 0 })
  if (kind === 'create' || kind === 'update') return ofFile(kind, acct, f)
  if (kind === 'delete') return ofDelete(acct, f)
  if (kind === 'reload') {
    if (!f || isUnknownResult(f)) return { cls: f ? 'U' : 'A', refresh: RELOAD_KEYS, remove: [] }
    return { cls: 'N', refresh: [], remove: [] }
  }
  if (kind === 'my_token') return ofMyToken(f)
  if (isTeamWrite(kind)) return ofTeam(kind, f)
  return ofAction(acct, f)
}

/** The Codex login's terminal rows: which keys a finished login marks stale. */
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

/** A failed Codex `start` changes no file; only a same-name or a missing account says the list is out of date. */
export const planStart = (error: unknown): WritePlan => ({ cls: 'N', refresh: ['account_exists', 'account_not_found'].includes(asFailure(error)?.code ?? '') ? [ACCOUNTS] : [], remove: [] })

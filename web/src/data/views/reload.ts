// What a reload said, worded for a person. The gateway answers each source
// with a result and, for an invalid one, a phrase from a closed list; this
// file maps the phrases to the page's words and decides when "nothing
// changed" may be said (only when there are no results and no watcher errors).

import type { Reload, ReloadSource, Status } from '../contract'
import type { Failure } from '../errors'
import { isUnknownResult } from './writes'

export type ReloadResult = ReloadSource['result']
export type LastReload = NonNullable<Status['last_reload']>

/** The closed phrases of `ReloadSource.reason`, each with the key of its words under `reload.reason.*`. */
export const REASON_KEYS: Readonly<Record<string, string>> = {
  'no YAML document': 'noYaml',
  'more than one YAML document': 'manyYaml',
  'YAML syntax error': 'yamlSyntax',
  'unknown field': 'unknownField',
  'wrong value type': 'wrongType',
  'duplicate key': 'duplicateKey',
  'plugin entry is empty': 'pluginEmpty',
  'plugin config is invalid': 'pluginConfig',
  'model list entry is empty': 'modelEntryEmpty',
  'model table is invalid': 'modelTable',
  'policy table is invalid': 'policyTable',
  'records is invalid': 'records',
  'events is invalid': 'events',
  'projects is invalid': 'projects',
  'admin.trusted_proxies is invalid': 'trustedProxies',
  'admin.secret_env has been removed': 'secretEnvRemoved',
  'admin.state_dir is required': 'stateDirRequired',
  'admin.state_dir is invalid': 'stateDirInvalid',
  'proxy is invalid': 'proxy',
  'listen is invalid': 'listen',
  'data_dir is required': 'dataDirRequired',
  'data_dir is invalid': 'dataDirInvalid',
  'shutdown_wait is invalid': 'shutdownWait',
  'listen, data_dir and admin changes require a restart': 'restart',
  'project name is already used by a stored project': 'projectNameStored',
  'static key id is already used by a stored key': 'staticKeyIdStored',
  'configuration file is invalid': 'configInvalid',
  'account file is invalid': 'accountInvalid',
}

export interface ReasonWords {
  /** The key under `reload.reason.*`; null for a phrase the table does not know. */
  key: string | null
  /** The phrase as the gateway wrote it, without the line. */
  phrase: string
  line: number | null
}

const LINE = /^(.*) \(line (\d+)\)$/

/** The words of a reason; a phrase outside the table stays verbatim and is marked unknown. */
export function reasonWords(reason: string | null): ReasonWords | null {
  if (reason === null || reason === '') return null
  const m = LINE.exec(reason)
  const phrase = m ? (m[1] ?? reason) : reason
  const line = m ? Number(m[2]) : null
  const key = Object.prototype.hasOwnProperty.call(REASON_KEYS, phrase) ? (REASON_KEYS[phrase] ?? null) : null
  return { key, phrase, line }
}

/** Results that need a person; `skipped` is shown as itself and never as success. */
export const PROBLEM_RESULTS: ReadonlySet<ReloadResult> = new Set<ReloadResult>(['invalid', 'refused', 'failed'])

const RANK: Record<ReloadResult, number> = { invalid: 0, refused: 0, failed: 0, skipped: 1, applied: 2 }

export interface ReloadItem {
  source: string
  result: ReloadResult
  problem: boolean
  reason: ReasonWords | null
}

export type ReloadVerdict = 'unchanged' | 'applied' | 'attention'

export interface ReloadView {
  /** `unchanged` only for no results and no watcher errors; `applied` only when every source applied and the watcher said nothing. */
  verdict: ReloadVerdict
  items: ReloadItem[]
  counts: Record<ReloadResult, number>
  watchErrors: string[]
}

const isResult = (r: string): r is ReloadResult => Object.hasOwn(RANK, r)
const FAILED: ReloadResult = 'failed'

/** A result outside the closed list is not an applied one: it is counted and worded as a failure. */
export function reloadView(answer: Pick<Reload, 'results' | 'watch_errors'>): ReloadView {
  const counts: Record<ReloadResult, number> = { applied: 0, invalid: 0, refused: 0, skipped: 0, failed: 0 }
  const results = answer.results.map((r) => ({ ...r, result: isResult(r.result) ? r.result : FAILED }))
  for (const r of results) counts[r.result]++
  const items = results
    .map((r) => ({ source: r.source, result: r.result, problem: PROBLEM_RESULTS.has(r.result), reason: reasonWords(r.reason) }))
    .sort((a, b) => RANK[a.result] - RANK[b.result])
  const quiet = answer.watch_errors.length === 0
  const verdict: ReloadVerdict = answer.results.length === 0 && quiet ? 'unchanged' : quiet && counts.applied === answer.results.length ? 'applied' : 'attention'
  return { verdict, items, counts, watchErrors: answer.watch_errors }
}

/** True when the latest reload request left a source unapplied or the watcher reporting errors: the dot on the gateway section. */
export const reloadProblem = (last: LastReload | null | undefined): boolean => !!last && (last.watch_errors.length > 0 || last.results.some((r) => PROBLEM_RESULTS.has(r.result)))

export type ReloadFailure = { kind: 'unknown'; cause: 'unavailable' | 'timeout' | 'network' } | { kind: 'refused' }

/**
 * A reload that returned no answer. 503, 504 and a broken answer all leave the
 * outcome unknown (the files are already on disk and nothing is rolled back);
 * anything else was refused at the door and changed nothing.
 */
export function reloadFailure(failure: Failure | null): ReloadFailure {
  const f: Failure = failure ?? { code: 'network_error', status: 0 }
  if (!isUnknownResult(f)) return { kind: 'refused' }
  return { kind: 'unknown', cause: f.code === 'reload_unavailable' ? 'unavailable' : f.code === 'reload_timeout' ? 'timeout' : 'network' }
}

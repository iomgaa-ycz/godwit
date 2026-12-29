// The settings page, composed from the contract's answers: the failure modes
// side by side, the caller keys, the fourteen plugin slots and the facts of
// the running gateway. Words come from the page; this file only decides what
// each answer says.

import type { CallsWindow, Config, FailureRule, Plugins, PolicyTable, Status } from '../contract'
import { coverOf, type Cover } from './account'

export type PolicyField = keyof PolicyTable

/** The fourteen parameters of a failure mode, in the order the page reads them. */
export const POLICY_FIELDS: readonly PolicyField[] = ['retry_budget', 'max_rounds', 'backoff_base', 'backoff_max', 'round_wait_max', 'stall', 'deadline', 'fallback', 'on_full', 'pushback', 'unreached', 'transient', 'source_dead', 'request_rejected']

/** A number a cell shows: a span of time, a count, or what the gateway wrote when it is neither. */
export type Quantity = { kind: 'dur'; ms: number } | { kind: 'count'; n: string } | { kind: 'unlimited' } | { kind: 'raw'; text: string }

const UNIT_MS: Record<string, number> = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, 'μs': 1e-3, ms: 1, s: 1000, m: 60_000, h: 3_600_000 }

/** A Go duration ("1m30s", "90s", "0s") in milliseconds; null when it is not one. */
export function parseGoDuration(text: string): number | null {
  if (text === '0') return 0
  const parts = [...text.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h)/g)]
  if (parts.length === 0 || parts.map((m) => m[0]).join('') !== text) return null
  return parts.reduce((sum, m) => sum + Number(m[1]) * (UNIT_MS[m[2]] ?? 0), 0)
}

const duration = (text: string): Quantity => {
  const ms = parseGoDuration(text)
  return ms === null ? { kind: 'raw', text } : { kind: 'dur', ms }
}

/** The stall window of a mode that leaves `stall` unset: the engine's own (`internal/kernel/engine/stall.go`). */
export const ENGINE_STALL_MS = 300_000

/** What a mode does when every account is full; unset reads as end (`mergePolicy`). */
export const fullOf = (v: string | null | undefined): 'end' | 'wait' => (v === 'wait' ? 'wait' : 'end')

const count = (text: string): Quantity => (text === 'unlimited' ? { kind: 'unlimited' } : /^\d+$/.test(text) ? { kind: 'count', n: text } : { kind: 'raw', text })

export interface RuleParts {
  retry: boolean
  count: boolean
  max: Quantity
}

/**
 * What one mode says of one parameter. `key` names the wording under the
 * page's `policy.v.*`; an unset parameter says "the call kind's default" and
 * never a number of its own, save `stall`, `on_full` and `fallback`, which say
 * what the engine uses. `raw` is the value as the configuration writes it,
 * null when the mode leaves it out.
 */
export interface Clause {
  field: PolicyField
  key: string
  value: Quantity | null
  rule: RuleParts | null
  raw: string
}

const rawOf = (v: unknown): string =>
  v === null || v === undefined
    ? 'null'
    : typeof v === 'object'
      ? `{${Object.entries(v)
          .map(([k, x]) => `${k}: ${x}`)
          .join(', ')}}`
      : String(v)
const unset = (field: PolicyField): Clause => ({ field, key: 'default', value: null, rule: null, raw: 'null' })
const said = (field: PolicyField, key: string, value: Quantity | null, raw: unknown): Clause => ({ field, key, value, rule: null, raw: rawOf(raw) })

function ruleClause(field: PolicyField, rule: FailureRule): Clause {
  return { field, key: 'rule', value: null, rule: { retry: rule.retry, count: rule.count, max: count(rule.max_failures) }, raw: rawOf(rule) }
}

/** What one parameter says, from the table as the gateway sent it (null = unset). */
export function clauseOf(field: PolicyField, table: PolicyTable): Clause {
  const v = table[field]
  if (field === 'stall' && v == null) return said(field, 'stall_unset', { kind: 'dur', ms: ENGINE_STALL_MS }, v)
  if (field === 'on_full') return said(field, table.on_full == null ? 'on_full_unset' : `on_full_${fullOf(table.on_full)}`, null, v)
  if (field === 'fallback') return said(field, v == null ? 'fallback_unset' : v ? 'fallback_on' : 'fallback_off', null, v)
  if (v === null || v === undefined) return unset(field)
  if (typeof v === 'object') return ruleClause(field, v)
  const text = String(v)
  if (field === 'retry_budget' || field === 'max_rounds') return text === 'unlimited' ? said(field, `${field}_unlimited`, null, v) : said(field, field, count(text), v)
  if (field === 'round_wait_max' && text === 'stall') return said(field, 'round_wait_stall', null, v)
  if (field === 'deadline' && text === 'none') return said(field, 'deadline_none', null, v)
  return said(field, field, duration(text), v)
}

export interface FallbackRow {
  model: string
  fallback: string[]
}

export interface PolicyCard {
  name: string
  /** The mode this one derives from; null for standard and for modes a plugin provides. */
  base: string | null
  builtin: boolean
  plugin: string | null
  clauses: Clause[]
  /** Models that may use this mode and have a fallback list; none unless the mode says it may switch model (`mergePolicy` takes an unset `fallback` as no). */
  fallbacks: FallbackRow[]
}

export function policyCards(config: Pick<Config, 'policies' | 'models'>): PolicyCard[] {
  return config.policies.map((p) => {
    const mayUse = (m: Config['models'][number]) => m.policies === null || m.policies.includes(p.name)
    const switches = p.table.fallback === true
    return {
      name: p.name,
      base: p.base,
      builtin: p.builtin,
      plugin: p.plugin,
      clauses: POLICY_FIELDS.map((field) => clauseOf(field, p.table)),
      fallbacks: switches ? config.models.filter((m) => m.fallback.length > 0 && mayUse(m)).map((m) => ({ model: m.model, fallback: m.fallback })) : [],
    }
  })
}

/** The four parameters that tell a mode's character, for its card. */
export const TRAITS: readonly PolicyField[] = ['max_rounds', 'stall', 'on_full', 'fallback']

/** The parameters that say what to do about one kind of failure; the others say how long and how often. */
export const FAILURE_FIELDS: ReadonlySet<PolicyField> = new Set<PolicyField>(['pushback', 'unreached', 'transient', 'source_dead', 'request_rejected'])

export interface PolicyRow {
  field: PolicyField
  /** One clause per mode, in the order of the cards. */
  cells: Clause[]
  /** The compared modes do not all do the same here. */
  differs: boolean
}

/** The clause an unset parameter stands for where the engine fills it in. */
const ENGINE_KEYS: Record<string, string> = { on_full_unset: 'on_full_end', fallback_unset: 'fallback_off' }

/**
 * What a clause does, for telling modes apart. A written value that equals
 * the engine's own is no difference, and a kind of failure that ends the call
 * at once ends it whatever its count and its limit say.
 */
const effectOf = (c: Clause): string => (c.rule ? (c.rule.retry ? JSON.stringify(c.rule) : 'end') : c.value ? JSON.stringify(c.value) : (ENGINE_KEYS[c.key] ?? c.key))

const setsSomething = (card: PolicyCard): boolean => card.clauses.some((c) => c.raw !== 'null')

/**
 * The modes a comparison is between. A mode that sets nothing takes every
 * default, so it would differ from the others in every row: it is left out
 * while two others remain.
 */
export function comparedCards(cards: readonly PolicyCard[]): readonly PolicyCard[] {
  const own = cards.filter(setsSomething)
  return own.length > 1 ? own : cards
}

/** The modes side by side: one row per parameter, one cell per mode. */
export function policyRows(cards: readonly PolicyCard[]): PolicyRow[] {
  const compared = new Set(comparedCards(cards))
  return POLICY_FIELDS.map((field, i) => ({
    field,
    cells: cards.map((card) => card.clauses[i]),
    differs: new Set(cards.filter((card) => compared.has(card)).map((card) => effectOf(card.clauses[i]))).size > 1,
  }))
}

export type KeysError = 'no_service' | 'interface_mismatch' | 'failed' | 'unknown'

export interface Byok {
  allowed: boolean
  /** Why not, when not: the gateway does not allow it at all, or this key does not. */
  blocked: 'gateway' | 'key' | null
}

/** A caller may bring its own upstream key only when the gateway and the key both allow it. */
export const byokOf = (gateway: boolean, key: boolean): Byok => (gateway && key ? { allowed: true, blocked: null } : { allowed: false, blocked: gateway ? 'key' : 'gateway' })

export interface KeyRow {
  /** Equal ids are listed in the order given; the index keeps their rows apart. */
  rowKey: string
  id: string
  projects: string[]
  /** What a call that names no project gets from this key; null when the plugin does not say. */
  noProject: Config['keys'][number]['no_project']
  /** Calls over the last 24 hours; null while the count is not known. */
  calls: number | null
  byok: Byok
}

/** `cover` says what the counts cover when the grouping was read: a span the ledger has nothing for leaves the counts unknown (not zero), a clipped one is only part of the day. */
export type KeyListing = { kind: 'unlisted'; error: KeysError } | { kind: 'listed'; complete: boolean; rows: KeyRow[]; cover?: Cover }

const KEYS_ERRORS: ReadonlySet<string> = new Set(['no_service', 'interface_mismatch', 'failed'])

/** `stats` is the `key_id` grouping of the last 24 hours; without it the calls column stays unknown. */
export function keyListing(config: Pick<Config, 'keys' | 'keys_listed' | 'keys_complete' | 'keys_error' | 'byok'>, stats: { window?: Pick<CallsWindow, 'from' | 'to' | 'clipped'>; groups?: readonly { key: string | null; calls: number }[] } | undefined): KeyListing {
  if (!config.keys_listed) return { kind: 'unlisted', error: config.keys_error !== null && KEYS_ERRORS.has(config.keys_error) ? config.keys_error : 'unknown' }
  const calls = new Map<string, number>()
  for (const g of stats?.groups ?? []) if (g.key !== null) calls.set(g.key, g.calls)
  const cover = stats?.window ? coverOf(stats.window) : undefined
  const rows = config.keys.map((k, i) => ({
    rowKey: `${k.id}#${i}`,
    id: k.id,
    projects: k.projects,
    noProject: k.no_project,
    calls: stats && cover?.kind !== 'empty' ? (calls.get(k.id) ?? 0) : null,
    byok: byokOf(config.byok, k.byok),
  }))
  return { kind: 'listed', complete: config.keys_complete, rows, ...(cover ? { cover } : {}) }
}

/** The slots in the order the call passes them, then the ones beside it. */
export const SLOT_ORDER: readonly string[] = ['ingress', 'kind', 'auth', 'transform', 'cache', 'meter', 'strategy', 'upstream', 'translator', 'policy', 'observer', 'sink', 'store', 'api']

/** Plugins the console never lists. */
const HIDDEN_PLUGINS: ReadonlySet<string> = new Set(['typesafe-systemone', 'systemone'])

const isHidden = (id: string): boolean => HIDDEN_PLUGINS.has(id) || HIDDEN_PLUGINS.has(id.slice(id.lastIndexOf('/') + 1))

export interface PluginRow {
  id: string
  builtin: boolean
  enabled: boolean
}

export interface SlotRow {
  slot: string
  onPath: boolean
  plugins: PluginRow[]
}

/** A plugin that declares several slots is listed in each of them. */
export function slotRows(plugins: Plugins): SlotRow[] {
  const rank = (slot: string): number => {
    const i = SLOT_ORDER.indexOf(slot)
    return i < 0 ? SLOT_ORDER.length : i
  }
  return plugins.slots
    .map((s, i) => ({ s, i }))
    .sort((a, b) => rank(a.s.slot) - rank(b.s.slot) || a.i - b.i)
    .map(({ s }) => ({
      slot: s.slot,
      onPath: s.on_path,
      plugins: s.plugins.filter((p) => !isHidden(p.id)).map((p) => ({ id: p.id, builtin: p.builtin, enabled: p.enabled })),
    }))
}

/** A contract instant (up to nine fractional digits) as the reader's clock shows it; the instant itself is never rewritten for a request. */
export function formatInstant(instant: string, lang: string, timeZone?: string): string {
  const ms = Date.parse(instant.replace(/(\.\d{3})\d+/, '$1'))
  if (Number.isNaN(ms)) return instant
  const options: Intl.DateTimeFormatOptions = { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false, ...(timeZone ? { timeZone } : {}) }
  return new Intl.DateTimeFormat(lang, options).format(ms)
}

export interface ProcessFacts {
  version: string
  startedAt: string
}

export const processFacts = (status: Pick<Status, 'version' | 'process_start'>, lang: string, timeZone?: string): ProcessFacts => ({ version: status.version, startedAt: formatInstant(status.process_start, lang, timeZone) })

export interface ConfigFacts {
  listen: string
  configPath: string
  accountsDir: string
  /** Whether an outbound proxy is set; its address is never given. */
  proxySet: boolean
  forwardAllHeaders: boolean
  exposeAccountHeaders: boolean
}

export const configFacts = (c: Pick<Config, 'listen' | 'config_path' | 'accounts_dir' | 'proxy_set' | 'forward_all_headers' | 'expose_account_headers'>): ConfigFacts => ({
  listen: c.listen,
  configPath: c.config_path,
  accountsDir: c.accounts_dir,
  proxySet: c.proxy_set,
  forwardAllHeaders: c.forward_all_headers,
  exposeAccountHeaders: c.expose_account_headers,
})

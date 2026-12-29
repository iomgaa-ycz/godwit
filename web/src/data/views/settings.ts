import type { CallsWindow, Config, FailureRule, Plugins, PolicyTable, Status } from '../contract'
import { coverOf, type Cover } from './account'

export type PolicyField = keyof PolicyTable

export const POLICY_FIELDS: readonly PolicyField[] = ['retry_budget', 'max_rounds', 'backoff_base', 'backoff_max', 'round_wait_max', 'stall', 'deadline', 'fallback', 'on_full', 'pushback', 'unreached', 'transient', 'source_dead', 'request_rejected']

export type Quantity = { kind: 'dur'; ms: number } | { kind: 'count'; n: string } | { kind: 'unlimited' } | { kind: 'raw'; text: string }

const UNIT_MS: Record<string, number> = { ns: 1e-6, us: 1e-3, 'µs': 1e-3, 'μs': 1e-3, ms: 1, s: 1000, m: 60_000, h: 3_600_000 }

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

export const ENGINE_STALL_MS = 300_000

export const fullOf = (v: string | null | undefined): 'end' | 'wait' => (v === 'wait' ? 'wait' : 'end')

const count = (text: string): Quantity => (text === 'unlimited' ? { kind: 'unlimited' } : /^\d+$/.test(text) ? { kind: 'count', n: text } : { kind: 'raw', text })

export interface RuleParts {
  retry: boolean
  count: boolean
  max: Quantity
}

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
  base: string | null
  builtin: boolean
  plugin: string | null
  clauses: Clause[]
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

export const TRAITS: readonly PolicyField[] = ['max_rounds', 'stall', 'on_full', 'fallback']

export const FAILURE_FIELDS: ReadonlySet<PolicyField> = new Set<PolicyField>(['pushback', 'unreached', 'transient', 'source_dead', 'request_rejected'])

export interface PolicyRow {
  field: PolicyField
  cells: Clause[]
  differs: boolean
}

const ENGINE_KEYS: Record<string, string> = { on_full_unset: 'on_full_end', fallback_unset: 'fallback_off' }

const effectOf = (c: Clause): string => (c.rule ? (c.rule.retry ? JSON.stringify(c.rule) : 'end') : c.value ? JSON.stringify(c.value) : (ENGINE_KEYS[c.key] ?? c.key))

const setsSomething = (card: PolicyCard): boolean => card.clauses.some((c) => c.raw !== 'null')

export function comparedCards(cards: readonly PolicyCard[]): readonly PolicyCard[] {
  const own = cards.filter(setsSomething)
  return own.length > 1 ? own : cards
}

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
  blocked: 'gateway' | 'key' | null
}

export const byokOf = (gateway: boolean, key: boolean): Byok => (gateway && key ? { allowed: true, blocked: null } : { allowed: false, blocked: gateway ? 'key' : 'gateway' })

export interface KeyRow {
  rowKey: string
  id: string
  projects: string[]
  noProject: Config['keys'][number]['no_project']
  calls: number | null
  byok: Byok
}

export type KeyListing = { kind: 'unlisted'; error: KeysError } | { kind: 'listed'; complete: boolean; rows: KeyRow[]; cover?: Cover }

const KEYS_ERRORS: ReadonlySet<string> = new Set(['no_service', 'interface_mismatch', 'failed'])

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

export const SLOT_ORDER: readonly string[] = ['ingress', 'kind', 'auth', 'transform', 'cache', 'meter', 'strategy', 'upstream', 'translator', 'policy', 'observer', 'sink', 'store', 'api']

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

// The accounts page and the shared account blocks, composed from the contract's
// answers: the three buckets, the state words, the manual entry and the
// operator actions, the model groups, the pool arithmetic.

import type { AccountRow, AccountState, PresetView, StateReason } from '../contract'

export type Bucket = 'normal' | 'resting' | 'attention'
export type Vendor = 'zhipu' | 'minimax' | 'deepseek' | 'qwen' | 'codex' | 'openai' | 'anthropic'

export const KNOWN_STATES: ReadonlySet<string> = new Set<AccountState>(['locked', 'balance_exhausted', 'quota_exhausted', 'breaker_open', 'half_open', 'cooling', 'low_balance', 'quota_tight', 'normal'])
export const KNOWN_REASONS: ReadonlySet<string> = new Set<StateReason>(['rate_limit', 'quota', 'source_dead', 'translation', 'model_unserved', 'other', 'credential_locked', 'breaker', 'balance_low', 'balance_exhausted', 'quota_tight', 'quota_window'])
const RESTING: ReadonlySet<string> = new Set(['cooling', 'breaker_open', 'half_open', 'quota_exhausted'])

type Judged = Pick<AccountRow, 'needs_person' | 'state'>

/** A person first; then what recovers by itself; the rest is normal. An unknown state counts as normal. */
export const bucketOf = (a: Judged): Bucket => (a.needs_person ? 'attention' : RESTING.has(a.state) ? 'resting' : 'normal')

export function countBuckets(accounts: readonly Judged[]): Record<Bucket, number> {
  const out: Record<Bucket, number> = { normal: 0, resting: 0, attention: 0 }
  for (const a of accounts) out[bucketOf(a)]++
  return out
}

export interface StateWords {
  /** The state as the contract sent it. */
  state: string
  stateKnown: boolean
  /** A reason worth a second word: `other`, a missing one and one that restates the state say nothing more than the state. */
  reason: string | null
  reasonKnown: boolean
  /** "Cooling because of a rate limit", with the time it ends. */
  rateLimited: boolean
}

/** The reasons whose words say what the state word already says, per state: shown beside it they would read twice. */
const RESTATES: Readonly<Record<string, ReadonlySet<string>>> = {
  locked: new Set(['credential_locked']),
  breaker_open: new Set(['breaker']),
  half_open: new Set(['breaker']),
  low_balance: new Set(['balance_low']),
  balance_exhausted: new Set(['balance_exhausted']),
  quota_tight: new Set(['quota_tight']),
  quota_exhausted: new Set(['quota']),
}

/** The reason worth a second word beside the state: null for a missing one, `other` and one that only restates the state. */
export function reasonBesideState(state: string, reason: string | null | undefined): string | null {
  if (!reason || reason === 'other') return null
  return Object.hasOwn(RESTATES, state) && RESTATES[state]?.has(reason) ? null : reason
}

export function stateWords(a: Pick<AccountRow, 'state' | 'state_reason' | 'recovers_at'>): StateWords {
  const reason = reasonBesideState(a.state, a.state_reason)
  return {
    state: a.state,
    stateKnown: KNOWN_STATES.has(a.state),
    reason,
    reasonKnown: reason === null || KNOWN_REASONS.has(reason),
    rateLimited: a.state === 'cooling' && a.state_reason === 'rate_limit' && a.recovers_at !== null,
  }
}

/** Only http and https open as links. */
export function safeUrl(url: string | null | undefined): string | null {
  if (!url) return null
  try {
    const u = new URL(url)
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.href : null
  } catch {
    return null
  }
}

export type Manual = { kind: 'edit' } | { kind: 'relogin' } | { kind: 'top_up'; url: string } | { kind: 'config' }
export type Ops = 'clear_cooldown' | 'restore_quota'

type Needy = Pick<AccountRow, 'needs_person' | 'credential_locked' | 'adapter'>
type Operable = Pick<AccountRow, 'state' | 'can_restore_quota'>

/** What a person can do about an account that needs one; null when no person is needed. */
export function manualEntry(a: Needy, preset: Pick<PresetView, 'top_up_url'> | null | undefined): Manual | null {
  if (!a.needs_person) return null
  if (a.credential_locked) return a.adapter === 'codex' ? { kind: 'relogin' } : { kind: 'edit' }
  const url = safeUrl(preset?.top_up_url)
  return url ? { kind: 'top_up', url } : { kind: 'config' }
}

export const secondaryRelogin = (a: Pick<AccountRow, 'adapter'>, primary: { manual: Manual } | { ops: Ops } | null): Manual | null =>
  a.adapter === 'codex' && !(primary && 'manual' in primary && primary.manual.kind === 'relogin') ? { kind: 'relogin' } : null

/** What the operator can do now, whether or not a person is needed. */
export function opsOf(a: Operable): Ops[] {
  const out: Ops[] = []
  if (a.state === 'cooling') out.push('clear_cooldown')
  if (a.state === 'quota_exhausted' && a.can_restore_quota) out.push('restore_quota')
  return out
}

/** The one button of a row: the manual entry if there is one, else the first operator action. */
export function primaryOf(a: Needy & Operable, preset: Pick<PresetView, 'top_up_url'> | null | undefined): { manual: Manual } | { ops: Ops } | null {
  const manual = manualEntry(a, preset)
  if (manual) return { manual }
  const ops = opsOf(a)[0]
  return ops ? { ops } : null
}

/** The operator action offered next to a manual entry: a cooling account that needs a person can still have its cooldown cleared. */
export function extraOpsOf(a: Needy & Operable, preset: Pick<PresetView, 'top_up_url'> | null | undefined): Ops | null {
  return manualEntry(a, preset) ? (opsOf(a)[0] ?? null) : null
}

/** What an account's preset says it reports; `unknown` until the presets are read (or for an id they do not list), `none` for a custom endpoint. */
export type MeterKind = PresetView['metering'] | 'unknown'
export const meteringOf = (a: Pick<AccountRow, 'preset'>, presets: ReadonlyMap<string, PresetView>): MeterKind => (a.preset === null ? 'none' : (presets.get(a.preset)?.metering ?? 'unknown'))

/** An account that has not reported anything yet: no quota object, or one with neither a window nor a balance. */
export const unread = (a: Pick<AccountRow, 'quota'>): boolean => a.quota === null || (a.quota.windows.length === 0 && (a.quota.balances ?? []).length === 0)

/** The icon of a preset, by its id; custom endpoints and unknown presets have none. */
export function vendorOf(preset: string | null): Vendor | null {
  if (!preset) return null
  if (preset.startsWith('glm')) return 'zhipu'
  if (preset.startsWith('minimax')) return 'minimax'
  if (preset.startsWith('deepseek')) return 'deepseek'
  if (preset.startsWith('qwen') || preset.startsWith('bailian')) return 'qwen'
  if (preset === 'codex' || preset === 'openai' || preset === 'anthropic') return preset
  return null
}

/**
 * The names of the gateway's own presets, by ID: an account carries only the
 * ID, and a page that shows one reads no presets for its sake. A test holds
 * the list to the contract's case.
 */
export const PRESET_NAMES: ReadonlyMap<string, string> = new Map([
  ['glm-coding', 'GLM Coding Plan'],
  ['glm-coding-intl', 'GLM Coding Plan international'],
  ['minimax-token', 'MiniMax Token Plan'],
  ['minimax-token-intl', 'MiniMax Token Plan international'],
  ['openai', 'OpenAI'],
  ['deepseek', 'DeepSeek'],
  ['kimi-code', 'Kimi Code'],
  ['kimi-code-intl', 'Kimi Code international'],
  ['qwen', 'Qwen international'],
  ['qwen-cn', 'Qwen China'],
  ['qwen-token-plan', 'Qwen Token Plan'],
  ['bailian-token-plan', 'Bailian Token Plan'],
  ['anthropic', 'Anthropic'],
  ['codex', 'ChatGPT Codex'],
])

export interface AccountGroup {
  /** Kind and canonical model key: the identity of the group. A model named `none` is not the group of accounts without models. */
  id: string
  /** The model as it was spelt first (the configured spelling when there is one), or the key of one of the two unnamed groups. */
  key: string
  kind: 'model' | 'undiscovered' | 'none'
  callable: number
  rows: AccountRow[]
}

const GO_SPACE = /^[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+|[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+$/g

let orbitMin: Map<number, number> | null = null

/**
 * The smallest code point of each simple-case-folding class, as Go's
 * `unicode.SimpleFold` walks it. A lower or upper case mapping joins two
 * characters only when the folding does too (`ı` upper-cases to `I`, but the
 * two do not fold together); the classes are then closed by union.
 */
function orbits(): Map<number, number> {
  if (orbitMin) return orbitMin
  const parent = new Map<number, number>()
  const find = (x: number): number => {
    let r = x
    while ((parent.get(r) ?? r) !== r) r = parent.get(r) as number
    parent.set(x, r)
    return r
  }
  for (let cp = 0; cp < 0x20000; cp++) {
    if (cp >= 0xd800 && cp <= 0xdfff) continue
    const c = String.fromCodePoint(cp)
    for (const v of [c.toLowerCase(), c.toUpperCase()]) {
      const w = v.codePointAt(0) as number
      if (v === c || v.length !== String.fromCodePoint(w).length || !new RegExp(`^${c}$`, 'iu').test(v)) continue
      const [x, y] = [find(cp), find(w)]
      if (x !== y) parent.set(Math.max(x, y), Math.min(x, y))
    }
  }
  orbitMin = new Map([...parent.keys()].map((cp) => [cp, find(cp)]))
  return orbitMin
}

/** Each character to the smallest of its folding class, as `internal/modelkey` does: a name is the same model whatever its case or end spaces. */
export function modelKey(name: string): string {
  const min = orbits()
  let out = ''
  for (const c of name.replace(GO_SPACE, '')) out += String.fromCodePoint(min.get(c.codePointAt(0) as number) ?? (c.codePointAt(0) as number))
  return out
}

const neverFetched = (a: AccountRow): boolean => a.auto_models && (a.discovery === null || (a.discovery.fetched_at === null && a.discovery.models === null))

/** The group an account sits in: the first configured model it serves, else the first it serves, else an unnamed group. */
export function groupKeyOf(a: AccountRow, order: readonly string[]): { id: string; key: string; kind: AccountGroup['kind'] } {
  const served = new Set(a.models.map(modelKey))
  const hit = order.find((m) => served.has(modelKey(m))) ?? a.models[0]
  if (hit !== undefined) return { id: `model:${modelKey(hit)}`, key: hit, kind: 'model' }
  const kind = neverFetched(a) ? 'undiscovered' : 'none'
  return { id: kind, key: kind, kind }
}

/** Every account in exactly one group; configured models first in their order, then others by name, then the unnamed ones. */
export function groupAccounts(accounts: readonly AccountRow[], order: readonly string[]): AccountGroup[] {
  const groups = new Map<string, AccountGroup>()
  for (const a of accounts) {
    const { id, key, kind } = groupKeyOf(a, order)
    let g = groups.get(id)
    if (!g) {
      g = { id, key, kind, callable: 0, rows: [] }
      groups.set(id, g)
    }
    g.rows.push(a)
    if (a.callable) g.callable++
  }
  const keys = order.map(modelKey)
  const rank = (g: AccountGroup): number => (g.kind === 'model' ? (keys.includes(modelKey(g.key)) ? keys.indexOf(modelKey(g.key)) : order.length) : order.length + 1 + (g.kind === 'none' ? 1 : 0))
  return [...groups.values()].sort((x, y) => rank(x) - rank(y) || x.key.localeCompare(y.key))
}

/** The other models the account serves beyond the group it is shown in, each once, as they were spelt first. */
export function otherModelNames(a: AccountRow, groupKey: string): string[] {
  const seen = new Set([modelKey(groupKey)])
  return a.models.filter((m) => {
    const key = modelKey(m)
    return !seen.has(key) && seen.add(key)
  })
}

export const otherModels = (a: AccountRow, groupKey: string): number => otherModelNames(a, groupKey).length

export interface Pool {
  active: number
  /** 0 = no cap. */
  capacity: number
  /** Null when there is no cap. */
  free: number | null
}

export function poolOf(a: Pick<AccountRow, 'admission' | 'limits'>): Pool {
  const capacity = a.limits.max_concurrency
  return { active: a.admission.active, capacity, free: capacity > 0 ? Math.max(0, capacity - a.admission.active) : null }
}

/**
 * The groups whose model no account can take a call for now, by group ID. The
 * gateway says so for each model over every account that serves it, also the
 * ones shown under another model. Until it has answered, a group with no
 * callable account stands for it.
 */
export function downGroups(groups: readonly AccountGroup[], without: readonly string[] | undefined): Set<string> {
  const said = without && new Set(without.map((m) => `model:${modelKey(m)}`))
  return new Set(groups.filter((g) => (said ? said.has(g.id) : g.callable === 0)).map((g) => g.id))
}

/** How much a model's row says: no account serves it now, some of its accounts rest or need a person, nothing to say. */
const trouble = (g: AccountGroup, down: ReadonlySet<string>): number => (down.has(g.id) ? 0 : g.rows.some((a) => bucketOf(a) !== 'normal' || !a.callable) ? 1 : 2)

/**
 * The models a pool draws: the ones in trouble first, each kind in the table's
 * order, so load moves none of them. Past `max` the rest folds away, with how
 * many of it are in trouble too.
 */
export function foldModels(groups: readonly AccountGroup[], down: ReadonlySet<string>, max = 8): { shown: AccountGroup[]; rest: AccountGroup[]; troubled: number } {
  const sorted = [...groups].sort((x, y) => trouble(x, down) - trouble(y, down))
  const rest = sorted.slice(max)
  return { shown: sorted.slice(0, max), rest, troubled: rest.filter((g) => trouble(g, down) < 2).length }
}

/**
 * The accounts a model draws: first the ones that rest or need a person, as
 * with the models, then the others, each part in the table's order. So a chip
 * moves when its state does, never with its load. Past `max` the idle ones are
 * hidden first; `idle` says no other is.
 */
export function foldAccounts(rows: readonly AccountRow[], max = 10): { shown: AccountRow[]; hidden: number; idle: boolean } {
  const weight = (a: AccountRow): number => (bucketOf(a) !== 'normal' || !a.callable ? 0 : a.admission.active > 0 ? 1 : 2)
  const keep = new Set([...rows].sort((x, y) => weight(x) - weight(y)).slice(0, max))
  const hidden = rows.filter((a) => !keep.has(a))
  const last = (a: AccountRow): number => (weight(a) === 0 ? 0 : 1)
  return { shown: rows.filter((a) => keep.has(a)).sort((x, y) => last(x) - last(y)), hidden: hidden.length, idle: hidden.every((a) => weight(a) === 2) }
}

/** The preset an account was made from, by id. */
export const presetMap = (presets: readonly PresetView[] | undefined): Map<string, PresetView> => new Map((presets ?? []).map((p) => [p.id, p]))

/** A page reads the presets only for a row that may need its preset's top-up link (it needs a person for a reason other than a lock) or whose meter says nothing yet (the preset tells whether it ever will). */
export const needsPresets = (accounts: readonly Pick<AccountRow, 'preset' | 'needs_person' | 'credential_locked' | 'quota'>[] | undefined): boolean =>
  (accounts ?? []).some((a) => a.preset !== null && ((a.needs_person && !a.credential_locked) || unread(a)))

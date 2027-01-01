import { QUOTA_WARN, type quotaTone } from '../../../components/data/QuotaMeter'
import { snapshotNow, type Budget, type BudgetsAnswer, type MyKeyDetail, type MyOwnBudget, type MySharedBudget, type RateFields } from '../../../data'

export type Audience = 'admin' | 'member'
export type AnyBudget = (Budget | MyOwnBudget | MySharedBudget) & { key_expired?: true }
export type BudgetSettings = Pick<BudgetsAnswer, keyof RateFields | 'unpriced' | 'token_weights' | 'timezone'>
export type BudgetScope = 'global' | 'project' | 'user' | 'user_project' | 'key'
export type BudgetState = 'gone' | 'expired' | 'broken' | 'full' | 'over' | 'near' | 'almost' | 'backfilling' | 'counting' | 'watching'
type KeyLife = Pick<MyKeyDetail, 'id' | 'parent_id' | 'status' | 'expires_at'>

export const keyIdOf = (rule: AnyBudget): string | null => ('key_id' in rule ? rule.key_id : null)
const BY_CALENDAR: ReadonlySet<AnyBudget['cycle']> = new Set(['day', 'week', 'month'])
export const isByCalendar = ({ cycle }: Pick<AnyBudget, 'cycle'>): boolean => BY_CALENDAR.has(cycle)
export const isGone = (rule: AnyBudget): boolean => 'target_missing' in rule && rule.target_missing
export const isBackfilling = (rule: AnyBudget): boolean => 'backfilling' in rule && rule.backfilling

export function expiredKeys(keys: readonly KeyLife[] = []): ReadonlySet<string> {
  const past = new Set(keys.filter((k) => k.status === 'expired' || (k.expires_at !== null && Date.parse(k.expires_at) <= snapshotNow())).map((k) => k.id))
  return new Set(keys.filter((k) => past.has(k.id) || (k.parent_id !== null && past.has(k.parent_id))).map((k) => k.id))
}

export const withExpiry = <R extends Budget | MyOwnBudget>(rules: readonly R[], expired: ReadonlySet<string>): R[] => rules.map((r) => (r.key_id !== null && expired.has(r.key_id) ? { ...r, key_expired: true } : r))

export function scopeOf(rule: AnyBudget): BudgetScope {
  if (keyIdOf(rule) !== null) return 'key'
  const ofPerson = 'user_id' in rule ? rule.user_id !== null : 'key_id' in rule
  if (ofPerson) return rule.project === null ? 'user' : 'user_project'
  return rule.project === null ? 'global' : 'project'
}

export const shareOf = (rule: Pick<AnyBudget, 'used' | 'cap'>): number => (rule.cap === 0 ? 1 : rule.used / rule.cap)

export function stateOf(rule: AnyBudget): BudgetState {
  if (isGone(rule)) return 'gone'
  if (rule.key_expired) return 'expired'
  if (rule.problem !== null) return 'broken'
  if (rule.cap_reached) return rule.enforce ? 'full' : 'over'
  if (shareOf(rule) >= QUOTA_WARN) return rule.enforce ? 'near' : 'almost'
  if (isBackfilling(rule)) return 'backfilling'
  return rule.enforce ? 'counting' : 'watching'
}

const TONES: Partial<Record<BudgetState, ReturnType<typeof quotaTone>>> = { gone: 'stale', expired: 'stale', broken: 'stale', full: 'warn', over: 'warn', near: 'warn', almost: 'warn' }
export const toneOf = (rule: AnyBudget): ReturnType<typeof quotaTone> => TONES[stateOf(rule)] ?? 'ok'

export const refusesUncounted = (rule: AnyBudget, unpriced: 'deny' | 'allow'): boolean => rule.enforce && unpriced === 'deny'

export const inCurrency = (currency: string | null): RateFields => ({ currency, display_currency: null, display_rate: null, display_rate_source: null, display_rate_at: null, display_rate_stale: null })

export function ratesOf(answer: RateFields, { cap_currency }: Pick<AnyBudget, 'cap_currency'>): RateFields {
  return cap_currency === null || cap_currency === answer.currency ? answer : inCurrency(cap_currency)
}

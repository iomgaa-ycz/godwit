import type { Budget, BudgetCycle, BudgetMetric, CreateBudgetBody, CreateMyBudgetBody, MyOwnBudget, UpdateBudgetBody } from '../../../data'
import { MODEL_PATTERN_LIMIT } from '../../../data/views/budgets'
import type { BudgetScope } from './rules'

const MICROS = 1_000_000
const MICRO_DIGITS = 6
const NOTE_BYTES = 200
const HOURS_MOST = 168
const MONEY = /^(\d+|[1-9]\d{0,2}(?:[,，]\d{3})+)(?:\.(\d{0,6}))?$/
const COUNT = /^(\d+|[1-9]\d{0,2}(?:[,，]\d{3})+)$/

export const METRICS = ['list_cost', 'tokens', 'requests'] as const satisfies readonly BudgetMetric[]
export const CYCLES = ['hours', 'day', 'week', 'month', 'total'] as const satisfies readonly BudgetCycle[]
export const SCOPES = ['global', 'project', 'user', 'user_project', 'key'] as const satisfies readonly BudgetScope[]

export interface BudgetDraft {
  kind: BudgetScope
  project: string
  user: string
  key: string
  limited: boolean
  pattern: string
  metric: BudgetMetric
  cap: string
  cycle: BudgetCycle
  hours: string
  enforce: boolean
  note: string
}

export type BudgetTarget = Pick<BudgetDraft, 'kind'> & Partial<Pick<BudgetDraft, 'project' | 'user' | 'key' | 'pattern'>>
export type EditableBudget = Budget | MyOwnBudget
type CapProblem = 'capMissing' | 'moneyBad' | 'countBad' | 'capLarge'
export type DraftProblems = Partial<{ target: 'targetMissing'; pattern: 'patternMissing' | 'patternLong'; cap: CapProblem; hours: 'hoursBad'; note: 'noteLong' }>

export const draftOf = (target: BudgetTarget, metric: BudgetMetric): BudgetDraft => ({ project: '', user: '', key: '', pattern: '', limited: target.pattern !== undefined, metric, cap: '', cycle: 'month', hours: '5', enforce: true, note: '', ...target })

export function capText(cap: number, metric: BudgetMetric): string {
  if (metric !== 'list_cost') return String(cap)
  const rest = String(cap % MICROS).padStart(MICRO_DIGITS, '0').replace(/0+$/, '')
  return `${Math.floor(cap / MICROS)}${rest && `.${rest}`}`
}

export const editOf = (rule: EditableBudget): BudgetDraft => ({ ...draftOf({ kind: 'key' }, rule.metric), cap: capText(rule.cap, rule.metric), enforce: rule.enforce, note: rule.note ?? '' })

export function capOf(text: string, metric: BudgetMetric): number | CapProblem {
  const plain = text.trim()
  if (plain === '') return 'capMissing'
  const isMoney = metric === 'list_cost'
  const [, written, part = ''] = (isMoney ? MONEY : COUNT).exec(plain) ?? []
  if (written === undefined) return isMoney ? 'moneyBad' : 'countBad'
  const whole = written.replace(/[,，]/g, '')
  const cap = BigInt(isMoney ? whole + part.padEnd(MICRO_DIGITS, '0') : whole)
  return cap > BigInt(Number.MAX_SAFE_INTEGER) ? 'capLarge' : Number(cap)
}

const isTargeted = ({ kind, project, user, key }: BudgetDraft): boolean => {
  if (kind === 'key') return key !== ''
  return (project !== '' || !kind.endsWith('project')) && (user !== '' || !kind.startsWith('user'))
}

function limitProblems({ cap, metric, note }: BudgetDraft): DraftProblems {
  const read = capOf(cap, metric)
  return { ...(typeof read === 'string' ? { cap: read } : {}), ...(new TextEncoder().encode(note.trim()).length > NOTE_BYTES ? { note: 'noteLong' as const } : {}) }
}

export function problemsOf(draft: BudgetDraft, mode: 'create' | 'edit'): DraftProblems {
  if (mode === 'edit') return limitProblems(draft)
  const pattern = draft.pattern.trim()
  const hours = Number(draft.hours)
  return {
    ...limitProblems(draft),
    ...(isTargeted(draft) ? {} : { target: 'targetMissing' as const }),
    ...(!draft.limited || (pattern !== '' && [...pattern].length <= MODEL_PATTERN_LIMIT) ? {} : { pattern: pattern === '' ? ('patternMissing' as const) : ('patternLong' as const) }),
    ...(draft.cycle !== 'hours' || (/^\d+$/.test(draft.hours.trim()) && hours >= 1 && hours <= HOURS_MOST) ? {} : { hours: 'hoursBad' as const }),
  }
}

const limitsOf = (draft: BudgetDraft) => ({
  metric: draft.metric,
  cap: Number(capOf(draft.cap, draft.metric)),
  cycle: draft.cycle,
  enforce: draft.enforce,
  note: draft.note.trim(),
  ...(draft.cycle === 'hours' ? { cycle_hours: Number(draft.hours) } : {}),
  ...(draft.limited ? { model_pattern: draft.pattern.trim() } : {}),
})

export const bodyOf = (draft: BudgetDraft): CreateBudgetBody => ({
  ...limitsOf(draft),
  ...(draft.kind.endsWith('project') ? { project: draft.project } : {}),
  ...(draft.kind.startsWith('user') ? { user_id: draft.user } : {}),
  ...(draft.kind === 'key' ? { key_id: draft.key } : {}),
})

export const myBodyOf = (draft: BudgetDraft): CreateMyBudgetBody => ({ ...limitsOf(draft), key_id: draft.key })

export function changesOf(draft: BudgetDraft, rule: EditableBudget): Omit<UpdateBudgetBody, 'id'> {
  const cap = capOf(draft.cap, rule.metric)
  const note = draft.note.trim()
  return {
    ...(typeof cap === 'number' && cap !== rule.cap ? { cap } : {}),
    ...(draft.enforce !== rule.enforce ? { enforce: draft.enforce } : {}),
    ...(note !== (rule.note ?? '') ? { note } : {}),
  }
}

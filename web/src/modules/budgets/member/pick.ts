import type { MyBudgetsAnswer, MyKeyDetail, MyOwnBudget, MySharedBudget } from '../../../data'
import { stateOf, type BudgetState } from '../shared/rules'

export type MemberBudget = MyOwnBudget | MySharedBudget

export interface Picked {
  own: readonly MyOwnBudget[]
  shared: readonly MySharedBudget[]
}

export interface PickedForKey {
  key: readonly MyOwnBudget[]
  parent: readonly MyOwnBudget[]
  personal: readonly MyOwnBudget[]
  shared: readonly MySharedBudget[]
}

const URGENCY: Record<BudgetState, number> = { full: 0, broken: 1, over: 2, near: 3, almost: 3, backfilling: 4, counting: 4, watching: 4, expired: 5, gone: 6 }
const CALM = URGENCY.backfilling

export const needsAttention = (rule: MemberBudget): boolean => URGENCY[stateOf(rule)] < CALM
export const byUrgency = <R extends MemberBudget>(rules: readonly R[]): R[] => [...rules].sort((a, b) => URGENCY[stateOf(a)] - URGENCY[stateOf(b)])

export function pickForProject({ own, shared }: MyBudgetsAnswer, project: string): Picked {
  const reaches = (rule: MemberBudget): boolean => rule.project === null || rule.project === project
  return { own: own.filter((r) => r.key_id === null && reaches(r)), shared: shared.filter(reaches) }
}

function mayName({ bound_project, projects, no_project }: MyKeyDetail, project: string): boolean {
  if (bound_project !== null) return bound_project === project
  return projects.includes(project) || (no_project === 'personal' && project.startsWith('~'))
}

export function pickForKey({ own, shared }: MyBudgetsAnswer, item: MyKeyDetail, live: boolean): PickedForKey {
  const key = own.filter((r) => r.key_id === item.id)
  if (!live) return { key, parent: [], personal: [], shared: [] }
  const reaches = (rule: MemberBudget): boolean => rule.project === null || mayName(item, rule.project)
  return {
    key,
    parent: item.parent_id === null ? [] : own.filter((r) => r.key_id === item.parent_id),
    personal: own.filter((r) => r.key_id === null && reaches(r)),
    shared: shared.filter(reaches),
  }
}

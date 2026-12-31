import type { Budget, TeamKey } from '../../../data'
import { modelKey } from '../../../data/views/accounts'
import { isRegexPattern, modelFits } from '../../../data/views/budgets'
import { isGone, scopeOf } from './rules'

export const coversProject = (rule: Budget, project: string): boolean => !isGone(rule) && (rule.project === project || scopeOf(rule) === 'global')

function projectsOf(key: TeamKey): string[] {
  if (key.bound_project !== null) return [key.bound_project]
  return key.no_project === 'personal' ? [...key.projects, `~${key.owner_username}`] : key.projects
}

function coversModel({ model_pattern: pattern, matched_models: matched, matched_model_count: count }: Budget): (model: string) => boolean {
  if (pattern === null || !isRegexPattern(pattern.trim())) return modelFits(pattern) ?? (() => true)
  if (matched === null || matched.length < (count ?? 0)) return () => true
  const names = new Set(matched.map(modelKey))
  return (model) => names.has(modelKey(model))
}

const mayUseCovered = ({ model_access: access }: TeamKey, rule: Budget): boolean => access === null || access.all === true || (access.models ?? []).some(coversModel(rule))

export function coversKey(rule: Budget, key: TeamKey): boolean {
  if (rule.key_id === key.id) return true
  if (isGone(rule) || (rule.key_id !== null && rule.key_id !== key.parent_id) || !mayUseCovered(key, rule)) return false
  if (rule.key_id !== null) return true
  return (rule.user_id === null || rule.user_id === key.owner_id) && (rule.project === null || projectsOf(key).includes(rule.project))
}

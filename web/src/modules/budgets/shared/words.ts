import type { TFunction } from 'i18next'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { moneyText, shownIn } from '../../../components/money/amount'
import { snapshotNow, type BudgetMetric, type RateFields, type TokenWeights } from '../../../data'
import { fmtAhead, fmtDayTime, fmtInt, fmtList, fmtTokens } from '../../../lib/format'
import { NS_BUDGETS } from './i18n'
import { isBackfilling, keyIdOf, refusesUncounted, scopeOf, stateOf, type AnyBudget, type Audience } from './rules'

export type KeyNames = ReadonlyMap<string, string>

const WEIGHTS = ['input', 'output', 'cache_read', 'cache_write', 'cache_write_1h'] as const satisfies readonly (keyof TokenWeights)[]
const NO_NAMES: KeyNames = new Map()
const SIGNS = { exact: '', atLeast: '≥', lessThan: '<' }
const BY_WEEKDAY_MS = 6 * 86_400_000

function wordsOf(t: TFunction, lang: string, audience: Audience, keyNames: KeyNames) {
  const scope = (rule: AnyBudget): string => {
    const key = keyIdOf(rule)
    const user = 'username' in rule ? (rule.username ?? rule.user_id) : null
    return t(`scope.${audience}.${scopeOf(rule)}`, { project: rule.project, user, key: key === null ? null : (keyNames.get(key) ?? key) })
  }
  const models = ({ model_pattern, matched_models, matched_model_count }: AnyBudget): string => {
    if (model_pattern !== null) return model_pattern
    const count = matched_model_count ?? matched_models?.length ?? 0
    return matched_models === null ? t('models.all') : t('models.hidden', { count, n: count })
  }
  const cycle = ({ cycle, cycle_hours }: AnyBudget): string => (cycle === 'hours' ? t('cycle.hours', { count: cycle_hours ?? 1, n: cycle_hours ?? 1 }) : t(`cycle.${cycle}`))
  const metric = (rule: Pick<AnyBudget, 'metric'>): string => t(`metric.${rule.metric}`)
  const limit = (rule: AnyBudget): string => t('limit', { cycle: cycle(rule), metric: metric(rule) })
  const figure = (value: number, kind: BudgetMetric, rates: RateFields): string => {
    if (kind !== 'list_cost') return kind === 'tokens' ? fmtTokens(value, lang) : fmtInt(value, lang)
    const shown = shownIn(rates)
    if (shown === null) return ''
    const { text, sign } = moneyText({ micros: value }, shown, lang)
    return SIGNS[sign] + text
  }
  const resetAt = ({ cycle, cycle_end: end }: AnyBudget): string | null => {
    if (end === null) return null
    const [at, now] = [Date.parse(end), snapshotNow()]
    return cycle !== 'month' && at - now < BY_WEEKDAY_MS ? fmtAhead(at, now, lang) : fmtDayTime(at, now, lang)
  }
  const broken = (rule: AnyBudget, unpriced: 'deny' | 'allow'): string[] => {
    if (rule.problem === null) return []
    const isMine = rule.problem === 'currency_changed' && rule.managed_by === 'member'
    return [t(`broken.${isMine ? 'admin' : audience}.${rule.problem}`, { currency: rule.cap_currency }), t(refusesUncounted(rule, unpriced) ? 'broken.deny' : 'broken.allow')]
  }
  const would = (rule: AnyBudget, unpriced: 'deny' | 'allow'): string[] => {
    if (rule.enforce || !('would_reject_calls' in rule) || rule.would_reject_calls === 0) return []
    const isBare = unpriced === 'deny' && !rule.cap_reached && rule.unpriced_attempts > 0
    return [t(isBare ? 'said.wouldBare' : 'said.would', { count: rule.would_reject_calls, n: rule.would_reject_calls })]
  }
  const said = (rule: AnyBudget, unpriced: 'deny' | 'allow'): string[] => {
    const state = stateOf(rule)
    if (state === 'gone' || state === 'expired') return [t(`said.${state}`)]
    return [
      ...broken(rule, unpriced),
      ...(state === 'full' ? [t('said.full')] : []),
      ...would(rule, unpriced),
      ...(isBackfilling(rule) ? [t('said.backfilling')] : []),
    ]
  }
  return {
    scope,
    models,
    limit,
    figure,
    amount: (value: number, kind: BudgetMetric, rates: RateFields): string => (kind === 'list_cost' ? figure(value, kind, rates) : `${figure(value, kind, rates)} ${t(`unit.${kind}`)}`),
    resetAt,
    resets: (rule: AnyBudget): string => {
      const time = resetAt(rule)
      return time === null ? t('use.never') : t('use.resets', { time })
    },
    would,
    said,
    metric,
    name: (rule: AnyBudget): string => [scope(rule), models(rule), limit(rule)].join(' · '),
    managed: (rule: AnyBudget): string => {
      if (audience === 'member') return t(rule.managed_by === 'admin' ? 'managed.byAdmin' : 'managed.bySelf')
      return t(rule.origin === 'config' ? 'managed.config' : `managed.${rule.managed_by}`)
    },
    weights: (weights: TokenWeights): string => t('weights.rule', { parts: fmtList(WEIGHTS.map((kind) => `${t(`weights.${kind}`)} ×${weights[kind]}`), lang) }),
  }
}

export type BudgetWords = ReturnType<typeof wordsOf>

export function useBudgetWords(audience: Audience, keyNames: KeyNames = NO_NAMES): BudgetWords {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  return useMemo(() => wordsOf(t, i18n.language, audience, keyNames), [t, i18n.language, audience, keyNames])
}

import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { DataTable, type Column } from '../../components/blocks/DataTable'
import { FilterBar } from '../../components/blocks/FilterBar'
import { Bar } from '../../components/data/QuotaMeter'
import { Badge } from '../../components/ui/badge'
import { Na } from '../../components/ui/page'
import type { Budget, BudgetsAnswer, TeamKey } from '../../data'
import { fmtInt, fmtShare } from '../../lib/format'
import type { AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { useMedium, useNarrow } from '../../lib/narrow'
import { METRICS, SCOPES } from '../../modules/budgets/shared/form'
import { NS_BUDGETS } from '../../modules/budgets/shared/i18n'
import { BudgetPeek, type BudgetTopic } from '../../modules/budgets/shared/BudgetPeek'
import { BudgetStatus } from '../../modules/budgets/shared/Meter'
import { coversKey, coversProject } from '../../modules/budgets/shared/reach'
import { isBackfilling, isByCalendar, ratesOf, scopeOf, shareOf, stateOf, toneOf, type BudgetState } from '../../modules/budgets/shared/rules'
import type { BudgetWords, KeyNames } from '../../modules/budgets/shared/words'
import { NS } from './i18n'

const STATES = ['full', 'over', 'near', 'broken', 'gone', 'expired', 'backfilling', 'counting', 'watching'] as const satisfies readonly BudgetState[]
const SOURCES = ['config', 'admin', 'member'] as const
const TARGETS = ['project', 'user', 'key'] as const

export type BudgetFilters = Partial<Record<'scope' | 'metric' | 'state' | 'managed_by' | (typeof TARGETS)[number], string>>

const sourceOf = (rule: Budget): (typeof SOURCES)[number] => (rule.origin === 'config' ? 'config' : rule.managed_by)

const STATE_FITS: Partial<Record<string, (rule: Budget) => boolean>> = {
  near: (r) => stateOf(r) === 'near' || stateOf(r) === 'almost',
  backfilling: isBackfilling,
  watching: (r) => !r.enforce,
}

const FITS: Record<keyof BudgetFilters, (rule: Budget, value: string, key: TeamKey | undefined) => boolean> = {
  scope: (r, v) => scopeOf(r) === v,
  metric: (r, v) => r.metric === v,
  state: (r, v) => STATE_FITS[v]?.(r) ?? stateOf(r) === v,
  managed_by: (r, v) => sourceOf(r) === v,
  project: coversProject,
  user: (r, v) => r.user_id === v,
  key: (r, v, key) => (key === undefined ? r.key_id === v : coversKey(r, key)),
}

const fitsFilters = (rule: Budget, filters: BudgetFilters, keyOf: TeamKey | undefined): boolean =>
  (Object.entries(filters) as [keyof BudgetFilters, string | undefined][]).every(([name, value]) => value === undefined || FITS[name](rule, value, keyOf))

export function RuleTable({
  answer,
  plan,
  words,
  keyNames,
  keyOf,
  filters,
  selected,
  linkOf,
  onFilter,
}: {
  answer: BudgetsAnswer
  plan: boolean
  words: BudgetWords
  keyNames: KeyNames
  keyOf: TeamKey | undefined
  filters: BudgetFilters
  selected: string | undefined
  linkOf: (rule: Budget) => AppLink
  onFilter: (patch: BudgetFilters) => void
}) {
  const { t, i18n } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const narrow = useNarrow()
  const medium = useMedium()
  const { rules } = answer
  const rows = rules.filter((r) => fitsFilters(r, filters, keyOf))

  const figures = (r: Budget): string => {
    const rates = ratesOf(answer, r)
    return `${r.estimated > 0 ? '≈ ' : ''}${words.figure(r.used, r.metric, rates)} / ${words.figure(r.cap, r.metric, rates)}`
  }
  const behind = (r: Budget, shown: string, topics?: readonly BudgetTopic[]) => (
    <BudgetPeek rule={r} settings={answer} topics={topics} plan={plan}>
      {shown}
    </BudgetPeek>
  )
  const remarks = (r: Budget): string[] => {
    const missed = r.uncovered_aliases?.length ?? 0
    return [
      ...words.would(r, answer.unpriced),
      ...(r.unpriced_attempts > 0 ? [b('use.low', { count: r.unpriced_attempts, n: r.unpriced_attempts })] : []),
      ...(r.matched_model_count === 0 ? [b('models.none')] : []),
      ...(missed > 0 ? [t('aliases', { count: missed, n: missed })] : []),
    ]
  }

  const resetOf = (r: Budget) => {
    const time = words.resetAt(r)
    if (time === null) return <Na label={b('use.never')} />
    return isByCalendar(r) ? behind(r, time, ['zone']) : time
  }

  const status = (r: Budget) => (
    <span className="budg-state">
      <BudgetStatus rule={r} />
      {isBackfilling(r) && stateOf(r) !== 'backfilling' ? <Badge>{b('state.backfilling')}</Badge> : null}
      {remarks(r).map((line) => (
        <span key={line} className="budg-remark">
          {line}
        </span>
      ))}
    </span>
  )
  const asides = (r: Budget): string[] => (narrow ? [words.limit(r), words.resets(r)] : [])

  const target: Column<Budget> = {
    key: 'target',
    header: t('col.target'),
    primary: true,
    className: 'budg-target',
    cell: (r) => (
      <span className="budg-cut" title={words.scope(r)}>
        {words.scope(r)}
      </span>
    ),
    under: (r) => (
      <>
        <span className={['budg-cut budg-sub', r.model_pattern === null ? undefined : monoClass(r.model_pattern)].filter(Boolean).join(' ')} title={words.models(r)}>
          {words.models(r)}
        </span>
        {asides(r).map((line) => (
          <span key={line} className="budg-sub">
            {line}
          </span>
        ))}
        {medium ? <Badge>{words.managed(r)}</Badge> : null}
      </>
    ),
  }
  const limit: Column<Budget> = { key: 'limit', header: t('col.limit'), className: 'budg-limit', cell: (r) => (r.metric === 'tokens' ? behind(r, words.limit(r), ['weights']) : words.limit(r)) }
  const used: Column<Budget> = {
    key: 'used',
    header: t('col.used'),
    num: true,
    answer: true,
    cell: (r) => behind(r, figures(r), narrow ? undefined : ['timing', 'money']),
    under: (r) => (
      <>
        <span className="budg-share">
          <Bar value={shareOf(r)} tone={toneOf(r)} />
          <span className={toneOf(r) === 'warn' ? 'tone-warn' : undefined}>{fmtShare(shareOf(r))}</span>
        </span>
        {narrow ? status(r) : null}
      </>
    ),
  }
  const state: Column<Budget> = { key: 'state', header: t('col.state'), className: 'budg-status', cell: status }
  const resets: Column<Budget> = { key: 'resets', header: t('col.resets'), num: true, cell: resetOf }
  const source: Column<Budget> = { key: 'source', header: t('col.source'), cell: (r) => (r.managed_by === 'member' ? <Badge>{words.managed(r)}</Badge> : words.managed(r)) }

  const nameOf = (key: (typeof TARGETS)[number], value: string): string => {
    if (key === 'project') return value
    return key === 'key' ? (keyNames.get(value) ?? value) : (rules.find((r) => r.user_id === value)?.username ?? value)
  }
  const narrowed = TARGETS.flatMap((key) => {
    const value = filters[key]
    return value === undefined ? [] : [{ key, name: nameOf(key, value) }]
  })

  const covers = filters.key === undefined ? (filters.project === undefined ? undefined : 'project') : keyOf && 'key'

  return (
    <>
      <FilterBar
        filters={[
          { key: 'scope', label: t('col.target'), value: filters.scope, options: SCOPES.map((value) => ({ value, label: b(`form.kind.${value}`) })) },
          { key: 'metric', label: t('col.limit'), value: filters.metric, options: METRICS.map((value) => ({ value, label: b(`metric.${value}`) })) },
          { key: 'state', label: t('col.state'), value: filters.state, options: STATES.map((value) => ({ value, label: b(`state.${value}`) })) },
          { key: 'managed_by', label: t('col.source'), value: filters.managed_by, options: SOURCES.map((value) => ({ value, label: b(`managed.${value}`) })) },
        ]}
        onChange={(key, value) => onFilter({ [key]: value })}
        onClear={() => onFilter({ scope: undefined, metric: undefined, state: undefined, managed_by: undefined, project: undefined, user: undefined, key: undefined })}
      />
      {narrowed.length > 0 ? (
        <div className="budg-only">
          {narrowed.map(({ key, name }) => (
            <span key={key} className="fchip">
              <span>{t(`only.${key}`)}</span>
              <span className="fpill__value" title={name}>
                {name}
              </span>
              <button type="button" className="fchip__x" aria-label={t('clear', { name })} onClick={() => onFilter({ [key]: undefined })}>
                <X size={12} strokeWidth={2} aria-hidden="true" />
              </button>
            </span>
          ))}
          {covers === undefined ? null : <span className="budg-quiet tnum">{t(`covers.${covers}`, { count: rows.length, n: fmtInt(rows.length, i18n.language) })}</span>}
        </div>
      ) : null}
      <DataTable
        columns={narrow ? [target, used] : [target, limit, used, state, resets, ...(medium ? [] : [source])]}
        rows={rows}
        rowKey={(r) => r.id}
        rowId={(r) => r.id}
        rowLink={linkOf}
        rowClass={(r) => (r.id === selected ? 'is-selected' : undefined)}
        resetScroll={false}
        empty={t(rules.length === 0 ? 'none' : 'noMatch')}
        label={t('rulesTitle')}
      />
    </>
  )
}

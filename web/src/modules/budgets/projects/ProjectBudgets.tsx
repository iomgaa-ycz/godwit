import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { NumLink } from '../../../components/ui/num-link'
import { useBudgets } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { budgetsLink } from '../../../lib/links'
import type { ProjectMetricsSlotProps } from '../../../runtime'
import { NS_BUDGETS } from '../shared/i18n'
import { coversProject } from '../shared/reach'
import { stateOf } from '../shared/rules'
import { NS_BUDGETS_PROJECTS } from './i18n'
import { RuleList } from './RuleList'

const PRESSING = ['broken', 'full', 'near'] as const

export function ProjectBudgets({ project }: ProjectMetricsSlotProps) {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  const { t: own } = useTranslation(NS_BUDGETS_PROJECTS)
  const { data } = useBudgets()
  const rules = data?.rules.filter((r) => coversProject(r, project))
  const pressing = PRESSING.flatMap((state) => {
    const count = rules?.filter((r) => stateOf(r) === state).length ?? 0
    return count === 0 ? [] : [own(state, { count, n: fmtInt(count, i18n.language) })]
  })
  return (
    <div className="proj-kpi">
      <span className="proj-kpi__label">{t('title')}</span>
      {rules === undefined ? null : (
        <div className="proj-kpi__val-row">
          <NumLink to={budgetsLink({ project })} emph className="text-[20px] leading-[44px]">
            {rules.length === 0 ? own('none') : t('count', { count: rules.length, n: fmtInt(rules.length, i18n.language) })}
          </NumLink>
        </div>
      )}
      {pressing.length > 0 ? (
        <span className="proj-kpi__sub">
          <span className="tone-warn">{pressing.join(' · ')}</span>
        </span>
      ) : null}
    </div>
  )
}

export function ProjectBudgetsFoot({ project, stats }: ProjectMetricsSlotProps) {
  const query = useBudgets()
  if (query.data === undefined) return <DataState query={query} />
  return (
    <>
      <StaleNote query={query} />
      <RuleList key={project} rules={query.data.rules.filter((r) => coversProject(r, project))} answer={query.data} besideCalls={stats !== undefined} isRated={stats !== undefined && stats.currency !== null} />
    </>
  )
}

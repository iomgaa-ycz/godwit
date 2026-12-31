import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { Na } from '../../../components/ui/page'
import { isSumKnown } from '../../../components/money/amount'
import { useMyBudgets, type MyBudgetsAnswer } from '../../../data'
import type { MyHomeMetricsSlotProps, MyProjectMetricsSlotProps } from '../../../runtime'
import { NS_BUDGETS } from '../shared/i18n'
import { BudgetGroup } from './BudgetGroup'
import { BudgetNotes } from './BudgetNotes'
import { useOwnKeys } from './keys'
import { withExpiry } from '../shared/rules'
import { pickForProject, type Picked } from './pick'

const EVERY_MS = 15_000
const everything = (answer: MyBudgetsAnswer): Picked => answer
const hasRate = ({ stats }: MyHomeMetricsSlotProps): boolean => stats !== undefined && isSumKnown(stats.total.list_cost_micros, stats.total.list_unpriced_calls, stats.total.usage)

function Count({ of }: { of: (answer: MyBudgetsAnswer) => Picked }) {
  const { t } = useTranslation(NS_BUDGETS)
  const { data } = useMyBudgets()
  if (data === undefined) return <Na />
  const { own, shared } = of(data)
  const count = own.length + shared.length
  return <>{t('count', { count, n: count })}</>
}

function Progress({ of, isRated }: { of: (answer: MyBudgetsAnswer) => Picked; isRated: boolean }) {
  const { t } = useTranslation(NS_BUDGETS)
  const query = useMyBudgets({ every: EVERY_MS })
  const picked = query.data === undefined ? null : of(query.data)
  const { names, expired } = useOwnKeys(picked?.own.some((r) => r.key_id !== null) ?? false)
  if (query.data === undefined || picked === null) return <DataState query={query} />
  const rules = [...picked.own, ...picked.shared]
  return (
    <>
      <StaleNote query={query} />
      {rules.length > 0 ? (
        <section className="mbuds mbuds--page" aria-label={t('title')}>
          <div className="mbuds__pair">
            <BudgetGroup of="own" rules={withExpiry(picked.own, expired)} settings={query.data} names={names} />
            <BudgetGroup of="shared" rules={picked.shared} settings={query.data} names={names} />
          </div>
          <BudgetNotes rules={rules} settings={query.data} isRated={isRated} />
        </section>
      ) : null}
    </>
  )
}

export function HomeCount() {
  const { t } = useTranslation(NS_BUDGETS)
  return (
    <div>
      <dt>{t('title')}</dt>
      <dd className="tnum">
        <Count of={everything} />
      </dd>
    </div>
  )
}

export const HomeProgress = (props: MyHomeMetricsSlotProps) => <Progress of={everything} isRated={hasRate(props)} />

export function ProjectCount({ project }: MyProjectMetricsSlotProps) {
  const { t } = useTranslation(NS_BUDGETS)
  return (
    <div className="my-kpi">
      <span className="my-kpi__label">{t('title')}</span>
      <span className="tnum text-[20px] leading-[44px]">
        <Count of={(answer) => pickForProject(answer, project)} />
      </span>
    </div>
  )
}

export const ProjectProgress = ({ project, ...props }: MyProjectMetricsSlotProps) => <Progress of={(answer) => pickForProject(answer, project)} isRated={hasRate(props)} />

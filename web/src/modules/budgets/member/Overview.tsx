import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { Na } from '../../../components/ui/page'
import { useMyBudgets, type MyBudgetsAnswer } from '../../../data'
import type { MyProjectMetricsSlotProps } from '../../../runtime'
import { NS_BUDGETS } from '../shared/i18n'
import { BudgetGroup } from './BudgetGroup'
import { useOwnKeys } from './keys'
import { withExpiry } from '../shared/rules'
import { pickForProject, type Picked } from './pick'

const EVERY_MS = 15_000
const everything = (answer: MyBudgetsAnswer): Picked => answer

function Count({ of }: { of: (answer: MyBudgetsAnswer) => Picked }) {
  const { t } = useTranslation(NS_BUDGETS)
  const { data } = useMyBudgets()
  if (data === undefined) return <Na />
  const { own, shared } = of(data)
  const count = own.length + shared.length
  return <>{t('count', { count, n: count })}</>
}

function Progress({ of }: { of: (answer: MyBudgetsAnswer) => Picked }) {
  const { t } = useTranslation(NS_BUDGETS)
  const query = useMyBudgets({ every: EVERY_MS })
  const picked = query.data === undefined ? null : of(query.data)
  const { names, expired } = useOwnKeys(picked?.own.some((r) => r.key_id !== null) ?? false)
  if (query.data === undefined || picked === null) return <DataState query={query} />
  return (
    <>
      <StaleNote query={query} />
      {picked.own.length + picked.shared.length > 0 ? (
        <section className="mbuds mbuds--page" aria-label={t('title')}>
          <div className="mbuds__pair">
            <BudgetGroup of="own" rules={withExpiry(picked.own, expired)} settings={query.data} names={names} />
            <BudgetGroup of="shared" rules={picked.shared} settings={query.data} names={names} />
          </div>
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

export const HomeProgress = () => <Progress of={everything} />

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

export const ProjectProgress = ({ project }: MyProjectMetricsSlotProps) => <Progress of={(answer) => pickForProject(answer, project)} />

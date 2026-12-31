import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Chip } from '../../../components/ui/badge'
import { modelFits } from '../../../data/views/budgets'
import { fmtList } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import './budgets.css'
import { NS_BUDGETS } from './i18n'
import type { AnyBudget } from './rules'

const MOST = 20

export interface ModelCatalog {
  models: readonly string[]
  aliases?: readonly { alias: string; model: string }[]
}

function Covered({ title, models, count, uncovered }: { title: ReactNode; models: readonly string[]; count: number; uncovered: readonly string[] }) {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  return (
    <div className="bmodels">
      <span>{count === 0 ? t('models.none') : title}</span>
      {models.length > 0 ? (
        <span className="bmodels__list">
          {models.map((m) => (
            <Chip key={m} mono={monoClass(m) !== undefined}>
              {m}
            </Chip>
          ))}
          {count > models.length ? <span>{t('models.more', { n: count })}</span> : null}
        </span>
      ) : null}
      {uncovered.length > 0 ? <span className="tone-warn">{t('models.uncovered', { names: fmtList([...uncovered], i18n.language) })}</span> : null}
    </div>
  )
}

export function BudgetModels({ rule }: { rule: AnyBudget }) {
  const { t } = useTranslation(NS_BUDGETS)
  const { matched_models: models } = rule
  if (models === null) return <div className="bmodels">{t('models.all')}</div>
  const count = rule.matched_model_count ?? models.length
  const title = t(rule.model_pattern === null ? 'models.hidden' : 'models.matched', { count, n: count })
  return <Covered title={title} models={models} count={count} uncovered={('uncovered_aliases' in rule ? rule.uncovered_aliases : null) ?? []} />
}

export function PatternPreview({ pattern, catalog }: { pattern: string; catalog: ModelCatalog }) {
  const { t } = useTranslation(NS_BUDGETS)
  const fits = modelFits(pattern)
  if (fits === null) return <div className="bmodels">{t('models.unchecked')}</div>
  const hits = catalog.models.filter(fits)
  const missed = (catalog.aliases ?? []).filter((a) => fits(a.model) && !fits(a.alias)).map((a) => a.alias)
  return <Covered title={t('models.matched', { count: hits.length, n: hits.length })} models={hits.slice(0, MOST)} count={hits.length} uncovered={[...new Set(missed)]} />
}

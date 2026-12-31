import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { DataState, StaleNote } from '../../../components/blocks/DataState'
import { AppLinkTo } from '../../../components/ui/app-link'
import { useBudgets, useTeamKey, type Budget, type TeamKey } from '../../../data'
import { fmtInt } from '../../../lib/format'
import { budgetsLink } from '../../../lib/links'
import { useHasFeature, type KeySlotProps } from '../../../runtime'
import { RuleList } from '../projects/RuleList'
import { NS_BUDGETS } from '../shared/i18n'
import { coversKey } from '../shared/reach'
import { expiredKeys, withExpiry } from '../shared/rules'
import { NS_BUDGETS_KEYS } from './i18n'

const breadthOf = (rule: Budget, key: TeamKey): number => (rule.key_id === key.id ? 0 : rule.key_id !== null ? 1 : rule.user_id !== null ? 2 : rule.project !== null ? 3 : 4)

export function KeyBudgets({ item }: KeySlotProps) {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  const { t: own } = useTranslation(NS_BUDGETS_KEYS)
  const query = useBudgets()
  const besideCalls = useHasFeature('ledger')
  const parent = useTeamKey(item.parent_id ?? '').data
  const keyNames = useMemo(() => new Map([item, ...(parent ? [parent] : [])].map((k) => [k.id, k.name])), [item, parent])
  const covering = query.data?.rules.filter((r) => coversKey(r, item)).sort((a, b) => breadthOf(a, item) - breadthOf(b, item))
  const rules = covering && withExpiry(covering, expiredKeys(parent ? [item, parent] : [item]))
  return (
    <section className="keys-part" aria-label={t('title')}>
      <div className="keys-part__head">
        <h3 className="keys-part__title">{t('title')}</h3>
        <AppLinkTo link={budgetsLink({ key: item.id })} className="link">
          {own('all')}
        </AppLinkTo>
      </div>
      {query.data === undefined || rules === undefined ? (
        <DataState query={query} />
      ) : (
        <>
          <p className="keys-note">{rules.length === 0 ? own('none') : t('count', { count: rules.length, n: fmtInt(rules.length, i18n.language) })}</p>
          <RuleList key={item.id} rules={rules} answer={query.data} besideCalls={besideCalls} keyNames={keyNames} fromOf={(r) => (r.key_id !== null && r.key_id === item.parent_id ? own('inherited') : null)} />
        </>
      )}
      <StaleNote query={query} />
    </section>
  )
}

import { useSearch } from '@tanstack/react-router'
import { Plus } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { DataState, StaleNote } from '../../components/blocks/DataState'
import { rowLinkOf } from '../../components/blocks/DataTable'
import { useRewriteSearch } from '../../components/blocks/PageTabs'
import { useMayIncludePlans } from '../../components/money/plans'
import { Button } from '../../components/ui/button'
import { PageHeader } from '../../components/ui/page'
import { useBudgets, type Budget, type BudgetsAnswer } from '../../data'
import { budgetsLink } from '../../lib/links'
import type { BudgetTarget } from '../../modules/budgets/shared/form'
import { BudgetFootnotes } from '../../modules/budgets/shared/Footnotes'
import { NS_BUDGETS } from '../../modules/budgets/shared/i18n'
import { BudgetMoneyNote } from '../../modules/budgets/shared/MoneyNote'
import { withExpiry } from '../../modules/budgets/shared/rules'
import { useBudgetWords } from '../../modules/budgets/shared/words'
import { useHasFeature, useHasPermission } from '../../runtime'
import { Attention } from './Attention'
import './budgets-page.css'
import { NS } from './i18n'
import { NewBudget } from './NewBudget'
import { useExpiredKeys, useKeyNames, useKeyOf } from './roster'
import { RuleSheet } from './RuleSheet'
import { RuleTable, type BudgetFilters } from './RuleTable'

const POLL_MS = 15_000

type Address = BudgetFilters & { rule?: string }

const addressOf = (search: Record<string, unknown>): Address => Object.fromEntries(Object.entries(search).filter(([, v]) => v !== undefined && v !== '').map(([k, v]) => [k, String(v)]))

function startOf({ project, user, key }: BudgetFilters): BudgetTarget {
  if (key !== undefined) return { kind: 'key', key }
  if (user !== undefined) return project === undefined ? { kind: 'user', user } : { kind: 'user_project', user, project }
  return project === undefined ? { kind: 'global' } : { kind: 'project', project }
}

export default function BudgetsPage() {
  const { t } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const { rule: ruleId, ...filters } = addressOf(useSearch({ from: '/budgets' }))
  const rewrite = useRewriteSearch()
  const list = useBudgets({ every: POLL_MS })
  const canManage = useHasPermission('budgets.manage')
  const keyNames = useKeyNames()
  const expired = useExpiredKeys()
  const keyOf = useKeyOf(filters.key)
  const words = useBudgetWords('admin', keyNames)
  const plan = useMayIncludePlans()
  const create = useRef<HTMLButtonElement>(null)
  const [isCreating, setCreating] = useState(false)
  const [at, setAt] = useState(ruleId)
  if (at !== ruleId) {
    setAt(ruleId)
    if (ruleId !== undefined) setCreating(false)
  }

  const answer = list.data && { ...list.data, rules: withExpiry(list.data.rules, expired) }
  const open = answer?.rules.find((r) => r.id === ruleId)
  const show = (rule: string | undefined) => rewrite((prev) => ({ ...prev, rule }))
  const linkOf = (rule: Budget) => budgetsLink({ ...filters, rule: rule.id })
  const count = answer?.rules.length

  return (
    <div className="page">
      <PageHeader
        title={b('title')}
        meta={count === undefined ? undefined : <span className="budg-quiet tnum">{b('count', { count, n: count })}</span>}
        actions={
          canManage && answer ? (
            <>
              <BrowserOnly>{b('browserOnly')}</BrowserOnly>
              <Button
                ref={create}
                variant={isCreating || open ? 'secondary' : 'primary'}
                onClick={() => {
                  show(undefined)
                  setCreating(true)
                }}
              >
                <Plus size={14} strokeWidth={2} aria-hidden="true" />
                {b('form.title.create')}
              </Button>
            </>
          ) : undefined
        }
      />
      {answer === undefined ? (
        <DataState query={list} framed />
      ) : (
        <>
          <StaleNote query={list} />
          {ruleId !== undefined && open === undefined && !list.isFetching ? <p className="budg-quiet">{t('gone')}</p> : null}
          <Attention answer={answer} words={words} linkOf={linkOf} />
          <section className="budg-part" aria-labelledby="budg-rules">
            <h2 id="budg-rules" className="budg-title">
              {t('rulesTitle')}
            </h2>
            <RuleTable answer={answer} words={words} keyNames={keyNames} keyOf={keyOf} filters={filters} selected={open?.id} linkOf={linkOf} onFilter={(patch) => rewrite((prev) => ({ ...prev, ...patch }))} />
            <Notes answer={answer} plan={plan} />
          </section>
          {open ? <RuleSheet key={open.id} rule={open} answer={answer} words={words} plan={plan} canManage={canManage} onClose={() => show(undefined)} returnFocus={() => rowLinkOf(open.id)} /> : null}
          {isCreating && canManage ? (
            <NewBudget
              settings={answer}
              start={startOf(filters)}
              onDone={(id) => {
                setCreating(false)
                show(id)
              }}
              onClose={() => setCreating(false)}
              returnFocus={() => create.current}
            />
          ) : null}
        </>
      )}
    </div>
  )
}

function Notes({ answer, plan }: { answer: BudgetsAnswer; plan: boolean }) {
  const { t } = useTranslation(NS)
  const hasLedger = useHasFeature('ledger')
  const { rules, count_log: log } = answer
  if (rules.length === 0) return null
  return (
    <div className="budg-notes">
      <BudgetMoneyNote rules={rules} rates={answer} plan={plan} />
      <BudgetFootnotes rules={rules} settings={answer} besideCalls={hasLedger} />
      {log.storage === 'memory' ? <p>{t('memory')}</p> : null}
    </div>
  )
}

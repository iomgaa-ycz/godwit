import { useMemo, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import type { AttentionRow } from '../../../components/blocks/AttentionCard'
import { AppLinkTo } from '../../../components/ui/app-link'
import { buttonClass } from '../../../components/ui/button'
import { Joined } from '../../../components/ui/joined'
import { NumLink } from '../../../components/ui/num-link'
import { snapshotNow, useBudgets, useTeamKeys, type Budget, type BudgetsAnswer } from '../../../data'
import { fmtDayTime, fmtInt } from '../../../lib/format'
import { budgetsLink, settingsLink, type AppLink } from '../../../lib/links'
import { monoClass } from '../../../lib/mono'
import type { AttentionReport } from '../../../runtime'
import { NS_BUDGETS } from '../shared/i18n'
import { isGone, refusesUncounted, stateOf, type BudgetState } from '../shared/rules'
import { useBudgetWords } from '../shared/words'
import { NS_BUDGETS_OVERVIEW } from './i18n'
import './overview.css'

const NAMED = 3
const REREAD_MS = 60_000
const REACHED: readonly BudgetState[] = ['full', 'over']

const go = (link: AppLink, label: string): ReactNode => (
  <AppLinkTo link={link} className={buttonClass('secondary', 'sm')}>
    {label}
  </AppLinkTo>
)

const Name = ({ id }: { id: string }) => <span className={monoClass(id)}>{id}</span>

function BareModels({ models, refuses }: { models: BudgetsAnswer['unpriced_models']; refuses: boolean }) {
  const { t, i18n } = useTranslation(NS_BUDGETS_OVERVIEW)
  const rest = models.length - NAMED
  return (
    <div className="bbare">
      {models.slice(0, NAMED).map(({ model, upstream_models: upstream }) => (
        <span key={model}>
          <Trans
            t={t}
            i18nKey="bareOf"
            components={{
              m: <Name id={model} />,
              u: <Joined items={upstream.map((id) => <Name key={id} id={id} />)} />,
              c: <Joined items={upstream.map((id) => <Name key={id} id={`pricing.models.${id}`} />)} />,
            }}
          />
        </span>
      ))}
      {rest > 0 ? <span>{t('bareMore', { n: fmtInt(rest, i18n.language) })}</span> : null}
      <span>{t(refuses ? 'bareDeny' : 'bareAllow')}</span>
    </div>
  )
}

function brokenGroups({ rules, unpriced }: BudgetsAnswer): [string, Budget[]][] {
  const groups = new Map<string, Budget[]>()
  const broken = rules.filter((r) => stateOf(r) === 'broken')
  for (const rule of [...broken.filter((r) => r.enforce), ...broken.filter((r) => !r.enforce)]) {
    const key = `${rule.problem}-${rule.cap_currency}-${refusesUncounted(rule, unpriced)}`
    groups.set(key, [...(groups.get(key) ?? []), rule])
  }
  return [...groups]
}

export function useBudgetsAttention(): AttentionReport {
  const { t, i18n } = useTranslation(NS_BUDGETS_OVERVIEW)
  const lang = i18n.language
  const query = useBudgets({ every: REREAD_MS })
  const answer = query.data
  const needsKeys = answer?.rules.some((r) => r.key_id !== null && REACHED.includes(stateOf(r))) ?? false
  const keys = useTeamKeys({}, { enabled: needsKeys }).data?.keys
  const keyNames = useMemo(() => new Map(keys?.map((k) => [k.id, k.name])), [keys])
  const words = useBudgetWords('admin', keyNames)
  const { t: shared } = useTranslation(NS_BUDGETS)

  const reachedIn = ({ rules, unpriced }: BudgetsAnswer, state: 'full' | 'over'): AttentionRow[] =>
    rules
      .filter((r) => stateOf(r) === state)
      .map((rule) => ({
        key: `budgets-${rule.id}`,
        body: <Trans t={t} i18nKey={state} components={{ r: <NumLink to={budgetsLink({ rule: rule.id })} emph>{words.name(rule)}</NumLink> }} />,
        sub: [words.managed(rule), ...(state === 'full' ? [shared('broken.deny')] : words.said(rule, unpriced)), words.resets(rule)].join(' · '),
        action: go(budgetsLink({ rule: rule.id }), t('open')),
      }))

  const rowsOf = (from: BudgetsAnswer): AttentionRow[] => {
    const { failing_since: since, write_errors: errors } = from.count_log
    const bare = from.unpriced_models
    const refuses = from.rules.some((r) => r.metric === 'list_cost' && !isGone(r) && refusesUncounted(r, from.unpriced))
    return [
      ...(since === null
        ? []
        : [
            {
              key: 'budgets-log',
              body: <Trans t={t} i18nKey="log" components={{ l: <NumLink to={budgetsLink()} emph /> }} />,
              sub: t('logSub', { count: errors, n: fmtInt(errors, lang), since: fmtDayTime(Date.parse(since), snapshotNow(), lang) }),
              action: go(budgetsLink(), t('open')),
            },
          ]),
      ...brokenGroups(from).map(([key, rules]) => {
        const link = budgetsLink(rules.length === 1 ? { rule: rules[0]?.id } : { metric: 'list_cost' })
        return {
          key: `budgets-${key}`,
          body: <Trans t={t} i18nKey="broken" count={rules.length} values={{ n: fmtInt(rules.length, lang) }} components={{ n: <NumLink to={link} emph /> }} />,
          sub: rules[0] ? words.said({ ...rules[0], would_reject_calls: 0, backfilling: false }, from.unpriced).join(' · ') : null,
          action: go(link, t('open')),
        }
      }),
      ...reachedIn(from, 'full'),
      ...(bare.length === 0
        ? []
        : [
            {
              key: 'budgets-unpriced',
              body: <Trans t={t} i18nKey={refuses ? 'bare' : 'bareZero'} count={bare.length} values={{ n: fmtInt(bare.length, lang) }} components={{ n: <NumLink to={budgetsLink()} emph /> }} />,
              sub: <BareModels models={bare} refuses={refuses} />,
              action: go(settingsLink('pricing'), t('fix')),
            },
          ]),
      ...reachedIn(from, 'over'),
    ]
  }

  return {
    rows: answer ? rowsOf(answer) : [],
    failures: query.isError ? [{ key: 'budgets', what: t('unread'), query }] : [],
    waiting: !query.isSuccess,
    note: null,
  }
}

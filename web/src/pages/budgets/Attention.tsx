import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '../../components/ui/badge'
import { AppLinkTo } from '../../components/ui/app-link'
import { Button } from '../../components/ui/button'
import { snapshotNow, type Budget, type BudgetsAnswer, type UnpricedModel } from '../../data'
import { fmtDayTime, fmtInt } from '../../lib/format'
import { unpricedPricesLink, type AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { BudgetPeek } from '../../modules/budgets/shared/BudgetPeek'
import { NS_BUDGETS } from '../../modules/budgets/shared/i18n'
import { ratesOf, stateOf, type BudgetState } from '../../modules/budgets/shared/rules'
import type { BudgetWords } from '../../modules/budgets/shared/words'
import { NS } from './i18n'

const FIRST = 3

interface Matter {
  key: string
  title: string
  effects: string[]
  count: number
  body?: ReactNode
}

function Few<T>({ items, keyOf, children }: { items: readonly T[]; keyOf: (item: T) => string; children: (item: T) => ReactNode }) {
  const { t } = useTranslation(NS)
  const [all, setAll] = useState(false)
  const more = items.length - FIRST
  return (
    <>
      <ul className="budg-few">
        {(all ? items : items.slice(0, FIRST)).map((item) => (
          <li key={keyOf(item)}>{children(item)}</li>
        ))}
      </ul>
      {more > 0 ? (
        <Button variant="tertiary" size="xs" className="budg-more" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? t('attention.less') : t('attention.more', { n: more })}
        </Button>
      ) : null}
    </>
  )
}

function Unpriced({ models }: { models: readonly UnpricedModel[] }) {
  const { t } = useTranslation(NS)
  return (
    <>
      <Few items={models} keyOf={(m) => m.model}>
        {({ model, upstream_models: upstream }) => (
          <>
            <span className={monoClass(model)}>{model}</span>
            {upstream.map((name) => (
              <span key={name} className="budg-price">
                {t('attention.upstream')} <span className={monoClass(name)}>{name}</span>
              </span>
            ))}
          </>
        )}
      </Few>
      <AppLinkTo link={unpricedPricesLink()} className="link">
        {t('attention.pricing')}
      </AppLinkTo>
    </>
  )
}

export function Attention({ answer, plan, words, linkOf }: { answer: BudgetsAnswer; plan: boolean; words: BudgetWords; linkOf: (rule: Budget) => AppLink }) {
  const { t, i18n } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const { rules, unpriced, unpriced_models: models, count_log: log } = answer
  const inState = (state: BudgetState) => rules.filter((r) => stateOf(r) === state)

  const listed = (list: readonly Budget[], aside?: (rule: Budget) => ReactNode) => (
    <Few items={list} keyOf={(r) => r.id}>
      {(r) => (
        <>
          <AppLinkTo link={linkOf(r)} className="link" resetScroll={false}>
            {words.name(r)}
          </AppLinkTo>
          {aside ? <span className="budg-aside tnum">{aside(r)}</span> : null}
        </>
      )}
    </Few>
  )
  const figuresOf = (r: Budget, more: readonly string[] = []): ReactNode => {
    const rates = ratesOf(answer, r)
    const figures = `${r.estimated > 0 ? '≈ ' : ''}${words.figure(r.used, r.metric, rates)} / ${words.amount(r.cap, r.metric, rates)}`
    const shown =
      r.metric === 'list_cost' ? (
        <BudgetPeek rule={r} settings={answer} topics={['money']} plan={plan}>
          {figures}
        </BudgetPeek>
      ) : (
        figures
      )
    return (
      <>
        {shown}
        {[words.resets(r), ...more].map((line) => ` · ${line}`)}
      </>
    )
  }
  const matterOf = (kind: 'broken' | 'full' | 'over' | 'gone', list: readonly Budget[], effects: string[], aside?: (rule: Budget) => ReactNode): Matter[] =>
    list.length === 0 ? [] : [{ key: `${kind}:${effects.join()}`, title: t(`attention.${kind}`, { count: list.length, n: list.length }), effects, count: list.length, body: listed(list, aside) }]

  const broken = new Map<string, Budget[]>()
  const refusing = inState('broken').filter((r) => r.enforce)
  for (const r of [...refusing, ...inState('broken').filter((r) => !r.enforce)]) {
    const said = words.said({ ...r, would_reject_calls: 0, backfilling: false }, unpriced).join('\n')
    broken.set(said, [...(broken.get(said) ?? []), r])
  }
  const logEffects = (since: string): string[] => [
    t('attention.logSince', { since: fmtDayTime(Date.parse(since), snapshotNow(), i18n.language), n: fmtInt(log.write_errors, i18n.language) }),
    t('attention.logRestart'),
    t('attention.logCalls'),
    t('attention.logFix'),
  ]
  const matters: Matter[] = [
    ...(log.failing_since === null ? [] : [{ key: 'log', title: t('attention.log'), effects: logEffects(log.failing_since), count: 1 }]),
    ...[...broken].flatMap(([said, list]) => matterOf('broken', list, said.split('\n'))),
    ...matterOf('full', inState('full'), [b('said.full')], (r) => figuresOf(r)),
    ...(models.length === 0
      ? []
      : [{ key: 'unpriced', title: t('attention.unpriced', { count: models.length, n: models.length }), effects: [t(unpriced === 'deny' ? 'attention.unpricedDeny' : 'attention.unpricedAllow'), t('attention.unpricedFix')], count: models.length, body: <Unpriced models={models} /> }]),
    ...matterOf('over', inState('over'), [t('attention.overEffect')], (r) => figuresOf(r, words.said({ ...r, backfilling: false }, unpriced))),
    ...matterOf('gone', inState('gone'), [b('said.gone')]),
  ]
  const total = matters.reduce((sum, m) => sum + m.count, 0)

  return (
    <section className="budg-part" aria-labelledby="budg-attention">
      <header className="budg-head">
        <h2 id="budg-attention" className="budg-title">
          {t('attention.title')}
        </h2>
        {total > 0 ? <Badge tone="amber">{fmtInt(total, i18n.language)}</Badge> : null}
      </header>
      {total === 0 ? (
        <p className="budg-quiet">{t('attention.none')}</p>
      ) : (
        <ul className="budg-matters">
          {matters.map((m) => (
            <li key={m.key} className="budg-matter">
              <div className="budg-what">
                <h3 className="budg-name">{m.title}</h3>
                {m.effects.map((line) => (
                  <p key={line} className="budg-effect">
                    {line}
                  </p>
                ))}
              </div>
              {m.body ? <div className="budg-which">{m.body}</div> : null}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

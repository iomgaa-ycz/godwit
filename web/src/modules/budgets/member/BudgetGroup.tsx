import { ChevronDown, ChevronUp } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { AppLinkTo } from '../../../components/ui/app-link'
import { Button } from '../../../components/ui/button'
import type { MyBudgetsAnswer } from '../../../data'
import { myKeysLink } from '../../../lib/links'
import { monoClass } from '../../../lib/mono'
import { BudgetFacts, BudgetMeter, BudgetStatus } from '../shared/Meter'
import { BudgetModels } from '../shared/Models'
import { keyIdOf, stateOf, toneOf } from '../shared/rules'
import { useBudgetWords, type KeyNames } from '../shared/words'
import { NS_BUDGETS_MEMBER } from './i18n'
import './member.css'
import { byUrgency, needsAttention, type MemberBudget } from './pick'

const SHOWN = 3

function BudgetItem({ rule, settings, names, here, children }: { rule: MemberBudget; settings: MyBudgetsAnswer; names: KeyNames; here?: string; children?: ReactNode }) {
  const { t } = useTranslation(NS_BUDGETS_MEMBER)
  const words = useBudgetWords('member', names)
  const keyId = keyIdOf(rule)
  const { model_pattern: pattern, matched_models: matched } = rule
  const isRedacted = pattern === null && matched !== null
  const isOneName = matched?.length === 1 && matched[0] === pattern
  const isWarned = toneOf(rule) === 'warn' || stateOf(rule) === 'broken'
  const note = 'note' in rule ? rule.note : null
  return (
    <li className="mbud">
      <div className="mbud__head">
        <span className="mbud__scope">
          {keyId === null || keyId === here ? (
            words.scope(rule)
          ) : (
            <AppLinkTo link={myKeysLink(keyId)} className="link">
              {words.scope(rule)}
            </AppLinkTo>
          )}
        </span>
        <BudgetStatus rule={rule} />
      </div>
      <p className="mbud__what">
        <span>{words.limit(rule)}</span>
        {isRedacted ? null : <span className={pattern === null ? undefined : monoClass(pattern)}>{words.models(rule)}</span>}
        <span>{words.managed(rule)}</span>
      </p>
      <BudgetMeter rule={rule} settings={settings} audience="member" />
      <BudgetFacts rule={rule} settings={settings} audience="member" />
      {words.said(rule, settings.unpriced).map((line) => (
        <p key={line} className={isWarned ? 'mbud__said tone-warn' : 'mbud__said'}>
          {line}
        </p>
      ))}
      {matched === null || isOneName ? null : <BudgetModels rule={rule} />}
      {note ? <p className="mbud__said">{t('note', { note })}</p> : null}
      {children}
    </li>
  )
}

interface BudgetGroupProps<R extends MemberBudget> {
  of: 'own' | 'shared' | 'key' | 'child' | 'parent' | 'personal'
  rules: readonly R[]
  settings: MyBudgetsAnswer
  names: KeyNames
  here?: string
  whole?: boolean
  acts?: (rule: R) => ReactNode
  instead?: (rule: R) => ReactNode
}

export function BudgetGroup<R extends MemberBudget>({ of, rules, settings, names, here, whole = false, acts, instead }: BudgetGroupProps<R>) {
  const { t } = useTranslation(NS_BUDGETS_MEMBER)
  const [open, setOpen] = useState(false)
  if (rules.length === 0) return null
  const sorted = byUrgency(rules)
  const first = whole ? sorted.length : Math.max(SHOWN, sorted.filter(needsAttention).length)
  const rest = Math.max(0, sorted.length - first)
  return (
    <section className="mbuds__group" aria-label={t(`group.${of}.title`)}>
      <div className="mbuds__head">
        <h3 className="mbuds__title">{t(`group.${of}.title`)}</h3>
        <p className="mbuds__hint">{t(`group.${of}.hint`)}</p>
      </div>
      <ul className="mbuds__list">
        {(open ? sorted : sorted.slice(0, first)).map(
          (rule) =>
            instead?.(rule) ?? (
              <BudgetItem key={rule.id} rule={rule} settings={settings} names={names} here={here}>
                {acts?.(rule)}
              </BudgetItem>
            ),
        )}
      </ul>
      {rest > 0 ? (
        <Button variant="tertiary" size="xs" className="mbuds__more" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? <ChevronUp size={14} strokeWidth={2} aria-hidden="true" /> : <ChevronDown size={14} strokeWidth={2} aria-hidden="true" />}
          {open ? t('fewer') : t('more', { count: rest, n: rest })}
        </Button>
      ) : null}
    </section>
  )
}

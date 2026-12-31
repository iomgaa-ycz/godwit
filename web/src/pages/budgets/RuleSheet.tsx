import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BrowserOnly } from '../../components/account/BrowserOnly'
import { When } from '../../components/data/names'
import { AppLinkTo } from '../../components/ui/app-link'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Note } from '../../components/ui/note'
import { isUsableFocusTarget } from '../../components/ui/overlay'
import { DescList } from '../../components/ui/page'
import { Sheet, SheetSection } from '../../components/ui/sheet'
import { snapshotNow, type Budget, type BudgetsAnswer } from '../../data'
import { fmtDayTime } from '../../lib/format'
import { keysLink, projectLink, teamLink, type AppLink } from '../../lib/links'
import { monoClass } from '../../lib/mono'
import { BudgetConfirm } from '../../modules/budgets/shared/BudgetConfirm'
import { BudgetForm } from '../../modules/budgets/shared/BudgetForm'
import { BudgetFootnotes } from '../../modules/budgets/shared/Footnotes'
import { NS_BUDGETS } from '../../modules/budgets/shared/i18n'
import { BudgetFacts, BudgetMeter, BudgetStatus } from '../../modules/budgets/shared/Meter'
import { BudgetModels } from '../../modules/budgets/shared/Models'
import { BudgetMoneyNote } from '../../modules/budgets/shared/MoneyNote'
import { isBackfilling, stateOf } from '../../modules/budgets/shared/rules'
import type { BudgetWords } from '../../modules/budgets/shared/words'
import { KEYS_GATE, TEAM_GATE, useGate, useHasFeature } from '../../runtime'
import { NS } from './i18n'

type Act = 'reset' | 'delete'

interface RuleSheetProps {
  rule: Budget
  answer: BudgetsAnswer
  words: BudgetWords
  plan: boolean
  canManage: boolean
  onClose: () => void
  returnFocus: () => HTMLElement | null
}

export function RuleSheet({ rule, answer, words, plan, canManage, onClose, returnFocus }: RuleSheetProps) {
  const { t } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const panel = useRef<HTMLDivElement>(null)
  const opener = useRef<HTMLElement | null>(null)
  const [isEditing, setEditing] = useState(false)
  const [asked, setAsked] = useState<Act | null>(null)
  const editable = canManage && rule.origin === 'store'
  const stopEditing = () => {
    setEditing(false)
    panel.current?.focus({ preventScroll: true })
  }
  const ask = (act: Act, from: HTMLElement) => {
    opener.current = from
    setAsked(act)
  }

  return (
    <>
      <Sheet
        ref={panel}
        open
        onOpenChange={(open) => (open ? undefined : onClose())}
        keepOpenOn={() => true}
        returnFocus={returnFocus}
        className="sheet sheet--floating budg-sheet"
        title={words.scope(rule)}
        description={`${words.models(rule)} · ${words.limit(rule)}`}
        footer={
          canManage && !isEditing ? (
            <>
              <BrowserOnly>{b('browserOnly')}</BrowserOnly>
              {editable ? (
                <Button variant="tertiary" onClick={(e) => ask('delete', e.currentTarget)}>
                  {t('sheet.delete')}
                </Button>
              ) : null}
              <Button onClick={(e) => ask('reset', e.currentTarget)}>{t('sheet.reset')}</Button>
              {editable ? <Button onClick={() => setEditing(true)}>{t('sheet.edit')}</Button> : null}
            </>
          ) : null
        }
      >
        {isEditing && editable ? <BudgetForm audience="admin" settings={answer} rule={rule} onDone={stopEditing} onCancel={stopEditing} /> : <Details rule={rule} answer={answer} words={words} plan={plan} />}
      </Sheet>
      <BudgetConfirm
        act={asked ?? 'reset'}
        audience="admin"
        target={asked === null ? null : rule}
        name={words.name(rule)}
        onClose={() => setAsked(null)}
        onDone={() => (asked === 'delete' ? onClose() : undefined)}
        returnFocus={() => (opener.current && isUsableFocusTarget(opener.current) ? opener.current : panel.current)}
      />
    </>
  )
}

function useTargetLinks({ project, user_id: user, key_id: key }: Budget): { link: AppLink; label: string }[] {
  const { t } = useTranslation(NS)
  const hasTeam = useGate(TEAM_GATE)
  const hasKeys = useGate(KEYS_GATE)
  return [
    ...(project !== null ? [{ link: projectLink(project), label: t('sheet.project') }] : []),
    ...(user !== null && hasTeam ? [{ link: teamLink('members', { user }), label: t('sheet.user') }] : []),
    ...(key !== null && hasKeys ? [{ link: keysLink(key), label: t('sheet.key') }] : []),
  ]
}

function Details({ rule, answer, words, plan }: Pick<RuleSheetProps, 'rule' | 'answer' | 'words' | 'plan'>) {
  const { t, i18n } = useTranslation(NS)
  const { t: b } = useTranslation(NS_BUDGETS)
  const hasLedger = useHasFeature('ledger')
  const links = useTargetLinks(rule)
  const said = [...words.said(rule, answer.unpriced), ...(!rule.enforce && rule.would_reject_calls === 0 && !['gone', 'expired'].includes(stateOf(rule)) ? [t('sheet.noRefusal')] : [])]
  const at = (iso: string): string => fmtDayTime(Date.parse(iso), snapshotNow(), i18n.language)
  const item = (label: string, value: string | null, isMono = false) => (value === null || value === '' ? [] : [{ label: t(`sheet.${label}`), value, mono: isMono }])
  const moment = (label: string, iso: string | null) => (iso === null ? [] : [{ label: t(`sheet.${label}`), value: <When t={Date.parse(iso)} /> }])
  return (
    <>
      <div className="budg-now">
        <div className="budg-badges">
          <BudgetStatus rule={rule} />
          {isBackfilling(rule) && stateOf(rule) !== 'backfilling' ? <Badge>{t('sheet.backfilling')}</Badge> : null}
          {links.map(({ link, label }) => (
            <AppLinkTo key={label} link={link} className="link">
              {label}
            </AppLinkTo>
          ))}
        </div>
        {said.map((line) => (
          <p key={line} className="budg-effect">
            {line}
          </p>
        ))}
        {rule.origin === 'config' ? <Note>{t('sheet.fromConfig')}</Note> : null}
      </div>
      <SheetSection title={t('sheet.use')}>
        <BudgetMeter rule={rule} settings={answer} audience="admin" />
        <BudgetFacts rule={rule} settings={answer} audience="admin" />
        <BudgetMoneyNote rules={[rule]} rates={answer} plan={plan} />
        <BudgetFootnotes rules={[rule]} settings={answer} besideCalls={hasLedger} />
      </SheetSection>
      <SheetSection title={t('sheet.models')}>
        {rule.model_pattern === null ? null : <span className={monoClass(rule.model_pattern)}>{rule.model_pattern}</span>}
        <BudgetModels rule={rule} />
      </SheetSection>
      <SheetSection title={t('sheet.settings')}>
        <DescList
          items={[
            { label: t('sheet.window'), value: <span className="tnum">{rule.cycle_end === null ? t('sheet.openEnd', { from: at(rule.cycle_start) }) : `${at(rule.cycle_start)} – ${at(rule.cycle_end)}`}</span>, wide: true },
            ...moment('since', rule.counted_since),
            ...item('onFull', b(rule.enforce ? 'form.on' : 'form.off')),
            ...item('source', words.managed(rule)),
            ...item('currency', rule.cap_currency),
            ...moment('created', rule.created_at),
            ...moment('updated', rule.updated_at),
            ...item('note', rule.note),
            ...item('id', rule.id, true),
          ]}
        />
      </SheetSection>
    </>
  )
}

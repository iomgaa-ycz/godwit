import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../../components/ui/button'
import { Field, Input, Select, useFieldId } from '../../../components/ui/field'
import { FigurePeek } from '../../../components/ui/figure'
import { Note } from '../../../components/ui/note'
import { Segmented } from '../../../components/ui/segmented'
import { currencySign, shownIn } from '../../../components/money/amount'
import { useMoneyNotes } from '../../../components/money/RateNote'
import { createBudget, createMyBudget, updateBudget, updateMyBudget, useTeamWrite, type BudgetCycle, type BudgetMetric } from '../../../data'
import './budgets.css'
import { bodyOf, capOf, changesOf, CYCLES, draftOf, editOf, METRICS, myBodyOf, problemsOf, SCOPES, type BudgetDraft, type BudgetTarget, type EditableBudget } from './form'
import { NS_BUDGETS } from './i18n'
import { PatternPreview, type ModelCatalog } from './Models'
import { budgetProblem } from './problem'
import { inCurrency, ratesOf, type Audience, type BudgetScope, type BudgetSettings } from './rules'
import { useBudgetWords } from './words'

export interface BudgetTargets {
  projects: readonly string[]
  users: readonly { id: string; label: string }[]
  keys: readonly { id: string; label: string }[]
}

type BudgetFormTarget =
  | { rule: EditableBudget; start?: null; targets?: null; catalog?: null }
  | { rule?: null; start: BudgetTarget; targets: BudgetTargets | null; catalog: ModelCatalog | null }

export type BudgetFormProps = BudgetFormTarget & {
  audience: Audience
  settings: BudgetSettings
  onDone: (saved: EditableBudget) => void
  onCancel: () => void
}

function save(draft: BudgetDraft, audience: Audience, rule: EditableBudget | null): Promise<EditableBudget> {
  if (rule === null) return audience === 'admin' ? createBudget(bodyOf(draft)) : createMyBudget(myBodyOf(draft))
  const body = { id: rule.id, ...changesOf(draft, rule) }
  return audience === 'admin' ? updateBudget(body) : updateMyBudget(body)
}

function Pick({ label, value, options, onChange }: { label: string; value: string; options: readonly { id: string; label: string }[]; onChange: (value: string) => void }) {
  const { t } = useTranslation(NS_BUDGETS)
  const id = useFieldId('budget')
  return (
    <Field label={label} htmlFor={id}>
      <Select id={id} size="md" value={value} onChange={(e) => onChange(e.target.value)}>
        {value === '' ? <option value="">{t('form.pick')}</option> : null}
        {options.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </Select>
    </Field>
  )
}

export function BudgetForm({ rule = null, start = null, targets = null, catalog = null, audience, settings, onDone, onCancel }: BudgetFormProps) {
  const { t, i18n } = useTranslation(NS_BUDGETS)
  const words = useBudgetWords(audience)
  const id = useFieldId('budget')
  const [base] = useState(rule)
  const [draft, setDraft] = useState<BudgetDraft>(() => (rule ? editOf(rule) : draftOf(start ?? { kind: 'global' }, settings.currency === null ? 'tokens' : 'list_cost')))
  const [run, state, reset] = useTeamWrite<[BudgetDraft, Audience, EditableBudget | null], EditableBudget>('budget', save)
  const set = (patch: Partial<BudgetDraft>) => setDraft((d) => ({ ...d, ...patch }))
  const mode = rule ? 'edit' : 'create'
  const problems = problemsOf(draft, mode)
  const ready = Object.keys(problems).length === 0 && (base === null || Object.keys(changesOf(draft, base)).length > 0) && !state.pending
  const failed = budgetProblem(t, state, mode)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!ready) return
    const saved = await run(draft, audience, base)
    if (saved === null) return
    reset()
    onDone(saved)
  }

  const cap = capOf(draft.cap, draft.metric)
  const refusesAll = draft.enforce && cap === 0
  const isBelow = draft.enforce && rule !== null && typeof cap === 'number' && cap <= rule.used
  const isMoney = draft.metric === 'list_cost'
  const currency = rule ? rule.cap_currency : settings.currency
  const rates = rule ? ratesOf(settings, rule) : settings
  const shown = isMoney ? shownIn(rates) : null
  const moneyNotes = useMoneyNotes(rates, 'member')
  const capHint: ReactNode = refusesAll
    ? t('form.capZero')
    : isBelow
      ? t('form.capBelow', { used: words.amount(rule.used, rule.metric, inCurrency(rule.cap_currency)) })
      : draft.metric === 'tokens'
        ? words.weights(settings.token_weights)
        : problems.cap === 'capMissing'
          ? t('form.problem.capMissing')
          : null
  const capError = problems.cap === undefined || problems.cap === 'capMissing' ? null : t(`form.problem.${problems.cap}`)

  return (
    <form className="bform" aria-label={t(`form.title.${mode}`)} onSubmit={(e) => void submit(e)}>
      {audience === 'admin' && rule?.managed_by === 'member' ? <Note>{t('form.memberOwned')}</Note> : null}
      {failed ? <Note tone="error">{failed}</Note> : null}

      {targets ? (
        <>
          <Field label={t('form.scope')} htmlFor={`${id}-kind`} hint={problems.target ? t('form.problem.targetMissing') : null}>
            <Select id={`${id}-kind`} size="md" value={draft.kind} onChange={(e) => set({ kind: e.target.value as BudgetScope })}>
              {SCOPES.map((kind) => (
                <option key={kind} value={kind}>
                  {t(`form.kind.${kind}`)}
                </option>
              ))}
            </Select>
          </Field>
          {draft.kind.startsWith('user') ? <Pick label={t('form.user')} value={draft.user} options={targets.users} onChange={(user) => set({ user })} /> : null}
          {draft.kind.endsWith('project') ? <Pick label={t('form.project')} value={draft.project} options={targets.projects.map((p) => ({ id: p, label: p }))} onChange={(project) => set({ project })} /> : null}
          {draft.kind === 'key' ? <Pick label={t('form.key')} value={draft.key} options={targets.keys} onChange={(key) => set({ key })} /> : null}
        </>
      ) : null}

      {rule ? null : (
        <>
          <div className="bform__part">
            <div className="bform__head">
              <span className="field__label">{t('form.models')}</span>
              <Segmented
                label={t('form.models')}
                value={draft.limited ? 'some' : 'all'}
                onChange={(v) => set({ limited: v === 'some' })}
                options={[
                  { value: 'all', label: t('form.all') },
                  { value: 'some', label: t('form.some') },
                ]}
              />
            </div>
            {draft.limited ? (
              <>
                <Field label={t('form.pattern')} htmlFor={`${id}-pattern`} error={problems.pattern === 'patternLong' ? t('form.problem.patternLong') : null} hint={t('form.patternHint')}>
                  <Input id={`${id}-pattern`} size="md" className="bform__pattern" autoComplete="off" spellCheck={false} value={draft.pattern} invalid={problems.pattern === 'patternLong'} onChange={(e) => set({ pattern: e.target.value })} />
                </Field>
                {problems.pattern === undefined && catalog ? <PatternPreview pattern={draft.pattern} catalog={catalog} /> : null}
              </>
            ) : null}
          </div>
          <Field label={t('form.metric')} htmlFor={`${id}-metric`} hint={settings.currency === null ? t('form.noMoney') : null}>
            <Select id={`${id}-metric`} size="md" value={draft.metric} onChange={(e) => set({ metric: e.target.value as BudgetMetric })}>
              {METRICS.map((metric) => (
                <option key={metric} value={metric} disabled={metric === 'list_cost' && settings.currency === null}>
                  {t(`metric.${metric}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('form.cycle')} htmlFor={`${id}-cycle`}>
            <Select id={`${id}-cycle`} size="md" value={draft.cycle} onChange={(e) => set({ cycle: e.target.value as BudgetCycle })}>
              {CYCLES.map((cycle) => (
                <option key={cycle} value={cycle}>
                  {t(`form.every.${cycle}`)}
                </option>
              ))}
            </Select>
          </Field>
          {draft.cycle === 'hours' ? (
            <Field label={t('form.hours')} htmlFor={`${id}-hours`} error={problems.hours ? t('form.problem.hoursBad') : null}>
              <Input id={`${id}-hours`} size="md" inputMode="numeric" autoComplete="off" value={draft.hours} invalid={problems.hours !== undefined} onChange={(e) => set({ hours: e.target.value })} />
            </Field>
          ) : null}
        </>
      )}

      <Field label={t('form.cap')} htmlFor={`${id}-cap`} error={capError} hint={capHint}>
        <Input id={`${id}-cap`} size="md" inputMode={isMoney ? 'decimal' : 'numeric'} autoComplete="off" value={draft.cap} suffix={isMoney ? currency : t(`unit.${draft.metric}`)} invalid={capError !== null} onChange={(e) => set({ cap: e.target.value })} />
        {shown?.converted ? (
          <span className="field__hint bform__rate">
            <span>{t('form.capIn', { currency, sign: currencySign(shown.currency, i18n.language) })}</span>
            {typeof cap === 'number' && cap > 0 ? (
              <FigurePeek title={t('use.cap')} notes={moneyNotes}>
                <span className="tnum">≈ {words.figure(cap, draft.metric, rates)}</span>
              </FigurePeek>
            ) : null}
          </span>
        ) : null}
      </Field>
      <div className="bform__head">
        <span className="field__label">{t('form.enforce')}</span>
        <Segmented
          label={t('form.enforce')}
          value={draft.enforce ? 'on' : 'off'}
          onChange={(v) => set({ enforce: v === 'on' })}
          options={[
            { value: 'on', label: t('form.on') },
            { value: 'off', label: t('form.off') },
          ]}
        />
      </div>
      <Field label={t('form.note')} htmlFor={`${id}-note`} error={problems.note ? t('form.problem.noteLong') : null}>
        <Input id={`${id}-note`} size="md" autoComplete="off" placeholder={t('form.optional')} value={draft.note} invalid={problems.note !== undefined} onChange={(e) => set({ note: e.target.value })} />
      </Field>

      <div className="bform__acts">
        <Button variant="secondary" size="sm" disabled={state.pending} onClick={onCancel}>
          {t('cancel')}
        </Button>
        <Button type="submit" variant="primary" size="sm" disabled={!ready} aria-busy={state.pending}>
          {t(`form.submit.${mode}`)}
        </Button>
      </div>
    </form>
  )
}

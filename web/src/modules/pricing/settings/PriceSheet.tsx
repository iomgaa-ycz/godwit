import { Trash2 } from 'lucide-react'
import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../../components/ui/button'
import { Disclosure } from '../../../components/ui/disclosure'
import { Field, Input, Select, useFieldId } from '../../../components/ui/field'
import { Note } from '../../../components/ui/note'
import { Segmented } from '../../../components/ui/segmented'
import { Sheet } from '../../../components/ui/sheet'
import type { PriceOverride, Pricing } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { monoClass } from '../../../lib/mono'
import type { PerTokens } from './decimal'
import { amountIn, draftFrom, draftInUnit, emptyDraft, emptyTier, hourDoubles, isDefaulted, isSaved, MOST_TIERS, readDraft, setBody, textIn, type AmountProblem, type AmountProblems, type AmountsDraft, type DraftRead, type Field as Amount, type PriceDraft, type TierDraft } from './draft'
import { fromText } from './from'
import { NS_PRICING_SETTINGS } from './i18n'
import { accountPriced, AMOUNTS, currenciesOf, EVERY_MODEL, figure, inCurrency, listPriced, overridesOf, ratesByAccount, signOf, targetKey, viewCurrencies, type ModelRow, type PriceView, type Target } from './prices'
import type { EditorProps } from './RateSheet'
import { EditActs, EditNotes, Figures } from './SheetParts'
import { useEdit } from './useEdit'

type Scope = 'all' | 'account' | 'every'

const targetFor = (scope: Scope, account: string, model: string): Target => (scope === 'all' ? { account: null, upstream_model: model } : { account, upstream_model: scope === 'every' ? EVERY_MODEL : model })
const scopeOf = ({ account, upstream_model }: Target): Scope => (account === null ? 'all' : upstream_model === EVERY_MODEL ? 'every' : 'account')

function accountsFor(pricing: Pricing, row: ModelRow | null, start: string | null): string[] {
  const near = row ? row.accounts.map((a) => a.account) : []
  const all = near.length > 0 ? near : pricing.models.flatMap((m) => m.accounts.map((a) => a.account))
  return [...new Set([...all, ...(start === null ? [] : [start])])].sort((a, b) => a.localeCompare(b))
}

interface Pen {
  pricing: Pricing
  model: string
  currency: string
  per: PerTokens
}

function About({ amounts, field, pen }: { amounts: AmountsDraft; field: Amount; pen: Pen }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const { pricing, currency, per } = pen
  const micros = amountIn(amounts, field, per)
  const other = viewCurrencies(pricing).find((c) => c !== currency)
  if (!micros || other === undefined || inCurrency(micros, currency, other, pricing) === null) return null
  return <span className="tnum">{t('form.about', { price: `${signOf(other, i18n.language)}${figure(micros, currency, { currency: other, per }, pricing, i18n.language)}` })}</span>
}

function AmountField({ field, amounts, problem, pen, onChange }: { field: Amount; amounts: AmountsDraft; problem: AmountProblem | undefined; pen: Pen; onChange: (next: AmountsDraft) => void }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const id = useFieldId('price')
  const write = (text: string | null) => onChange({ ...amounts, [field]: text })
  const isBad = problem !== undefined && problem !== 'empty'
  const usual = field === 'cache_write_1h' ? (hourDoubles(pen.model, amountIn(amounts, 'cache_write', pen.per) ?? 0) ? 'form.hourDouble' : 'form.hourSame') : 'form.follows'
  const said = isDefaulted(field) && amounts[field] === null ? t(usual) : textIn(amounts, field).trim() === '' ? t('form.required') : null
  return (
    <Field
      label={t(`table.${field}`)}
      htmlFor={id}
      error={isBad ? t(problem === 'places' ? `problem.${pen.per}` : `problem.${problem}`) : null}
      hint={
        <span className="price-hint">
          {said === null ? null : <span>{said}</span>}
          <About amounts={amounts} field={field} pen={pen} />
        </span>
      }
    >
      <Input
        id={id}
        size="md"
        inputMode="decimal"
        autoComplete="off"
        prefix={signOf(pen.currency, i18n.language)}
        value={textIn(amounts, field)}
        invalid={isBad}
        onChange={(e) => write(e.target.value)}
        onBlur={() => (isDefaulted(field) && amounts[field]?.trim() === '' ? write(null) : undefined)}
      />
    </Field>
  )
}

const AmountFields = ({ fields, problems, ...rest }: { fields: readonly Amount[]; amounts: AmountsDraft; problems: AmountProblems; pen: Pen; onChange: (next: AmountsDraft) => void }) => (
  <div className="price-form__grid">
    {fields.map((field) => (
      <AmountField key={field} field={field} problem={problems[field]} {...rest} />
    ))}
  </div>
)

const TIER_FIELDS = [...AMOUNTS, 'cache_write_1h'] as const

function Tier({ n, tier, read, pen, onChange, onDrop }: { n: number; tier: TierDraft; read: DraftRead['tiers'][number] | undefined; pen: Pen; onChange: (next: TierDraft) => void; onDrop: () => void }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const id = useFieldId('above')
  const isBad = read !== undefined && read.above !== null && read.above !== 'empty'
  return (
    <fieldset className="price-tier">
      <legend className="sr-only">{t('form.tier', { n: fmtInt(n, i18n.language) })}</legend>
      <div className="price-tier__head">
        <span className="field__label">{t('form.tier', { n: fmtInt(n, i18n.language) })}</span>
        <Button variant="tertiary" size="xs" icon aria-label={`${t('form.dropTier')} ${n}`} onClick={onDrop}>
          <Trash2 size={14} strokeWidth={2} aria-hidden="true" />
        </Button>
      </div>
      <Field label={t('form.above')} htmlFor={id} error={isBad ? t(`problem.${read.above}`) : null} hint={tier.above.trim() === '' ? t('form.required') : null}>
        <Input id={id} size="md" inputMode="numeric" autoComplete="off" value={tier.above} invalid={isBad} onChange={(e) => onChange({ ...tier, above: e.target.value })} />
      </Field>
      <AmountFields fields={TIER_FIELDS} amounts={tier.amounts} problems={read?.amounts ?? {}} pen={pen} onChange={(amounts) => onChange({ ...tier, amounts })} />
    </fieldset>
  )
}

function Advanced({ draft, read, pen, onChange }: { draft: PriceDraft; read: DraftRead; pen: Pen; onChange: (next: PriceDraft) => void }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const [isOpen] = useState(draft.amounts.cache_write_1h !== null || draft.tiers.length > 0)
  const isFull = draft.tiers.length >= MOST_TIERS
  const tiers = (next: TierDraft[]) => onChange({ ...draft, tiers: next })
  return (
    <Disclosure className="price-adv" summary={t('form.advanced')} hint={t('form.advancedHint')} defaultOpen={isOpen}>
      <AmountFields fields={['cache_write_1h']} amounts={draft.amounts} problems={read.amounts} pen={pen} onChange={(amounts) => onChange({ ...draft, amounts })} />
      <div className="price-tiers">
        <span className="field__label">{t('form.tiers')}</span>
        <span className="field__hint">{t('form.tiersHint')}</span>
        {draft.tiers.map((tier, i) => (
          <Tier key={tier.id} n={i + 1} tier={tier} read={read.tiers[i]} pen={pen} onChange={(next) => tiers(draft.tiers.map((was) => (was.id === tier.id ? next : was)))} onDrop={() => tiers(draft.tiers.filter((was) => was.id !== tier.id))} />
        ))}
        {isFull ? (
          <span className="field__hint">{t('form.tiersFull', { n: MOST_TIERS })}</span>
        ) : (
          <Button size="xs" onClick={() => tiers([...draft.tiers, emptyTier(draft.tiers)])}>
            {t('form.addTier')}
          </Button>
        )}
      </div>
    </Disclosure>
  )
}

function useReference(pricing: Pricing, row: ModelRow | null, target: Target, currency: string) {
  const { t: ts } = useTranslation(NS_PRICING_SETTINGS)
  if (row === null || target.upstream_model === EVERY_MODEL) return null
  const overrides = overridesOf(pricing)
  if (target.account === null) {
    const priced = listPriced(row, overrides, pricing.currency, currency)
    return { priced, from: priced && fromText(ts, { price: priced.price, source: row.listSource, origin: row.listOrigin }) }
  }
  const account = row.accounts.find((a) => a.account === target.account)
  if (account === undefined) return null
  const priced = accountPriced(account, row.model, overrides, pricing.currency, currency)
  return { priced, from: priced && fromText(ts, { price: priced.price, source: account.price_source, origin: account.price_origin, rate: ratesByAccount(pricing).get(account.account) }) }
}

function Choice({ label, className = '', children }: { label: string; className?: string; children: ReactNode }) {
  return (
    <div className={`price-form__choice ${className}`}>
      <span className="field__label">{label}</span>
      {children}
    </div>
  )
}

interface PriceSheetProps extends EditorProps {
  row: ModelRow | null
  start: Target
  view: PriceView
}

export function PriceSheet({ pricing, row, start, view, reread, onDone, onClose, returnFocus }: PriceSheetProps) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const accountId = useFieldId('price')
  const accounts = accountsFor(pricing, row, start.account)
  const [scope, setScope] = useState<Scope>(() => scopeOf(start))
  const [account, setAccount] = useState(start.account ?? accounts[0] ?? '')
  const [per, setPer] = useState(view.per)
  const overrides = overridesOf(pricing)
  const model = row?.model ?? start.upstream_model ?? EVERY_MODEL
  const target = targetFor(scope, account, model)
  const named = target.upstream_model ?? EVERY_MODEL
  const live = overrides.get(targetKey(target)) ?? null
  const edit = useEdit(live, (saved: PriceOverride | null) => (saved?.price ? draftFrom(saved.price, per, saved.upstream_model ?? EVERY_MODEL) : emptyDraft(view.currency)))
  const { draft } = edit
  const read = readDraft(draft, per, named)
  const isSame = isSaved(live?.price ?? null, read.price, named)
  const canSave = read.price !== null && !isSame
  const reference = useReference(pricing, row, target, draft.currency)
  const pen: Pen = { pricing, model: named, currency: draft.currency, per }
  const title = t(row === null ? 'form.titleEvery' : 'form.title')

  const aim = (nextScope: Scope, nextAccount: string) => {
    setScope(nextScope)
    setAccount(nextAccount)
    edit.aim(overrides.get(targetKey(targetFor(nextScope, nextAccount, model))) ?? null)
  }
  const measure = (next: PerTokens) => {
    edit.show(draftInUnit(draft, per, next))
    setPer(next)
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (read.price === null || !canSave || edit.waiting) return
    if ((await edit.send({ set: setBody(target, read.price, edit.revision) })) !== null) onDone({ act: 'saved', target })
  }

  return (
    <Sheet
      open
      onOpenChange={(open) => (open ? undefined : onClose())}
      keepOpenOn={() => true}
      returnFocus={returnFocus}
      className="sheet sheet--floating price-sheet"
      title={title}
      description={row === null ? t('form.subEvery', { account }) : <span className={monoClass(model)}>{model}</span>}
    >
      <form className="price-form" aria-label={title} onSubmit={(e) => void submit(e)}>
        <EditNotes edit={edit} isSame={isSame} isCleared={live === null} reread={reread}>
          {live?.price ? (
            <>
              <p>{t('moved.theirs')}</p>
              <Figures priced={{ currency: live.price.currency, price: live.price }} currency={live.price.currency} per={per} pricing={pricing} />
            </>
          ) : null}
        </EditNotes>
        {row !== null && accounts.length > 0 ? (
          <Choice label={t('form.scope')} className="price-form__scope">
            <Segmented label={t('form.scope')} value={scope} onChange={(next) => aim(next, account)} options={(['all', 'account', 'every'] as const).map((value) => ({ value, label: t(`form.${value}`) }))} />
            {scope === 'all' ? null : (
              <Field label={t('form.pick')} htmlFor={accountId}>
                <Select id={accountId} size="md" value={account} onChange={(e) => aim(scope, e.target.value)}>
                  {accounts.map((id) => (
                    <option key={id} value={id}>
                      {id}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            <span className="field__hint">{t(scope === 'account' && row.list === null ? 'form.accountNoList' : `form.${scope}Note`)}</span>
          </Choice>
        ) : null}
        {live?.problem && live.price ? <Note tone="warning">{t('from.broken', { currency: live.price.currency })}</Note> : null}
        {reference && live === null ? (
          <div className="price-now">
            <span className="field__label">
              {t(reference.priced === null ? 'form.nowNone' : 'form.now')}
              {reference.from === null ? null : ` · ${reference.from}`}
            </span>
            {reference.priced === null ? null : <Figures priced={reference.priced} currency={draft.currency} per={per} pricing={pricing} />}
          </div>
        ) : null}
        <div className="price-form__units">
          <Choice label={t('form.currency')}>
            <Segmented label={t('form.currency')} value={draft.currency} onChange={(currency) => edit.change({ ...draft, currency })} options={currenciesOf(pricing, draft.currency).map((value) => ({ value, label: `${signOf(value, i18n.language)} ${value}` }))} />
          </Choice>
          <Choice label={t('form.per')}>
            <Segmented
              label={t('form.per')}
              value={per}
              onChange={measure}
              options={[
                { value: 'million', label: t('form.perMillion') },
                { value: 'thousand', label: t('form.perThousand') },
              ]}
            />
          </Choice>
        </div>
        <AmountFields fields={AMOUNTS} amounts={draft.amounts} problems={read.amounts} pen={pen} onChange={(amounts) => edit.change({ ...draft, amounts })} />
        <Advanced key={targetKey(target)} draft={draft} read={read} pen={pen} onChange={edit.change} />
        <EditActs edit={edit} canSave={canSave} isDone={edit.moved && isSame} isOverwrite={edit.moved && live !== null} onClose={onClose} />
      </form>
    </Sheet>
  )
}

import type { FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { AccountName } from '../../../components/data/names'
import { Button } from '../../../components/ui/button'
import { Field, Input, useFieldId } from '../../../components/ui/field'
import { Sheet } from '../../../components/ui/sheet'
import type { PriceOverride, Pricing } from '../../../data/contract'
import { readRate } from './decimal'
import { clearBody, rateBody } from './draft'
import { NS_PRICING_SETTINGS } from './i18n'
import { afterClear, overridesOf, ratesByAccount, targetKey, type Told } from './prices'
import { EditActs, EditNotes } from './SheetParts'
import { useEdit } from './useEdit'

export interface EditorProps {
  pricing: Pricing
  reread: () => void
  onDone: (told: Told) => void
  onClose: () => void
  returnFocus: () => HTMLElement | null
}

export function RateSheet({ account, pricing, reread, onDone, onClose, returnFocus }: EditorProps & { account: string }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const id = useFieldId('rate')
  const target = { account, upstream_model: null }
  const overrides = overridesOf(pricing)
  const live = overrides.get(targetKey(target)) ?? null
  const written = ratesByAccount(pricing).get(account)?.price_rate ?? ''
  const edit = useEdit(live, (saved: PriceOverride | null) => saved?.price_rate ?? written)
  const rate = readRate(edit.draft)
  const isSame = live !== null && rate.value === live.price_rate
  const problem = rate.problem === null || rate.problem === 'empty' ? null : t(rate.problem === 'bad' ? 'problem.rateBad' : 'problem.rateRange')
  const canSave = rate.value !== null && !isSame

  const finish = async (act: Told['act'], sent: ReturnType<typeof edit.send>) => {
    if ((await sent) !== null) onDone({ act, target })
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (rate.value !== null && canSave && !edit.waiting) void finish('saved', edit.send({ set: rateBody(account, rate.value, edit.revision) }))
  }

  return (
    <Sheet open onOpenChange={(open) => (open ? undefined : onClose())} keepOpenOn={() => true} returnFocus={returnFocus} className="sheet sheet--floating price-sheet" title={t('form.titleRate')} description={<AccountName id={account} link={false} />}>
      <form className="price-form" aria-label={t('form.titleRate')} onSubmit={submit}>
        <EditNotes edit={edit} isSame={isSame} isCleared={live === null} reread={reread}>
          <p>
            {t('moved.theirs')} <span className="tnum">{live?.price_rate}</span>
          </p>
        </EditNotes>
        <Field label={t('form.rate')} htmlFor={id} error={problem} hint={t('form.rateHint')}>
          <Input id={id} size="md" inputMode="decimal" autoComplete="off" prefix="×" value={edit.draft} invalid={problem !== null} onChange={(e) => edit.change(e.target.value)} />
        </Field>
        <EditActs
          edit={edit}
          canSave={canSave}
          isDone={edit.moved && isSame}
          isOverwrite={edit.moved && live !== null}
          onClose={onClose}
          aside={
            live === null ? null : (
              <span className="price-form__clear">
                <Button variant="tertiary" disabled={edit.state.pending || edit.waiting} onClick={() => void finish('cleared', edit.send({ clear: clearBody(target, edit.revision) }))}>
                  {t('act.clear')}
                </Button>
                <span className="price-after">{t(`after.${afterClear(target, null, overrides)}`)}</span>
              </span>
            )
          }
        />
      </form>
    </Sheet>
  )
}

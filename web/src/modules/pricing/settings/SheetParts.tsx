import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '../../../components/ui/button'
import { Note } from '../../../components/ui/note'
import type { Pricing } from '../../../data/contract'
import { fmtInt } from '../../../lib/format'
import { NS_PRICING } from '../shared/i18n'
import { priceProblem } from '../shared/problem'
import type { PerTokens } from './decimal'
import { FIELDS } from './draft'
import { NS_PRICING_SETTINGS } from './i18n'
import { figure, signOf, type Priced } from './prices'
import type { Edit } from './useEdit'

type Standing = Pick<Edit<unknown>, 'state' | 'moved' | 'waiting'>

export function Figures({ priced, currency, per, pricing }: { priced: Priced; currency: string; per: PerTokens; pricing: Pricing }) {
  const { t, i18n } = useTranslation(NS_PRICING_SETTINGS)
  const { tiers, ...amounts } = priced.price
  const sign = signOf(currency, i18n.language)
  const steps = [{ name: null, amounts }, ...tiers.map((tier) => ({ name: t('table.above', { n: fmtInt(tier.above, i18n.language) }), amounts: tier }))]
  return (
    <div className="price-figs">
      {steps.map(({ name, amounts: step }) => (
        <div key={name ?? ''}>
          {name === null ? null : <p className="tnum">{name}</p>}
          <dl>
            {FIELDS.map((field) => (
              <div key={field}>
                <dt>{t(`table.${field}`)}</dt>
                <dd className="tnum">
                  {sign}
                  {figure(step[field], priced.currency, { currency, per }, pricing, i18n.language)}
                </dd>
              </div>
            ))}
          </dl>
        </div>
      ))}
    </div>
  )
}

export function EditNotes({ edit, isSame, isCleared, reread, children }: { edit: Standing; isSame: boolean; isCleared: boolean; reread: () => void; children: ReactNode }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const { t: tp } = useTranslation(NS_PRICING)
  const failed = edit.state.failure?.code === 'revision_conflict' ? null : priceProblem(tp, edit.state)
  return (
    <>
      {failed ? <Note tone="error">{failed}</Note> : null}
      {edit.waiting ? (
        <Note
          tone="warning"
          action={
            <Button variant="secondary" size="xs" onClick={reread}>
              {t('moved.again')}
            </Button>
          }
        >
          {t('moved.waiting')}
        </Note>
      ) : null}
      {edit.moved && isSame ? <Note>{t('moved.same')}</Note> : null}
      {edit.moved && !isSame ? (
        <Note tone="warning" className="price-moved">
          <p>{t(isCleared ? 'moved.cleared' : 'moved.title')}</p>
          {isCleared ? null : children}
        </Note>
      ) : null}
    </>
  )
}

export function EditActs({ edit, canSave, isDone, isOverwrite, aside, onClose }: { edit: Standing; canSave: boolean; isDone: boolean; isOverwrite: boolean; aside?: ReactNode; onClose: () => void }) {
  const { t } = useTranslation(NS_PRICING_SETTINGS)
  const { pending } = edit.state
  return (
    <div className="price-form__acts">
      {aside}
      {isDone ? (
        <Button variant="primary" onClick={onClose}>
          {t('form.finish')}
        </Button>
      ) : (
        <>
          <Button variant="secondary" disabled={pending} onClick={onClose}>
            {t('form.cancel')}
          </Button>
          <Button type="submit" variant="primary" disabled={!canSave || pending || edit.waiting} aria-busy={pending}>
            {t(isOverwrite ? 'form.overwrite' : 'form.save')}
          </Button>
        </>
      )}
    </div>
  )
}

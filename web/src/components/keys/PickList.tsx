import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox } from '../ui/checkbox'
import { Input } from '../ui/field'
import { NS_KEYS } from './i18n'

/** From this many on, a list gets a field that narrows it. */
const MANY = 9

/** Several of a list, ticked one by one; what is picked stays picked while the filter hides it. */
export function PickList({ legend, titled = false, options, picked, onChange, label, aside }: { legend: string; /** The heading above already says the legend. */ titled?: boolean; options: readonly string[]; picked: readonly string[]; onChange: (picked: string[]) => void; label: (option: string) => ReactNode; aside?: (option: string) => ReactNode }) {
  const { t } = useTranslation(NS_KEYS)
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const shown = needle === '' ? options : options.filter((o) => o.toLowerCase().includes(needle))
  return (
    <fieldset className="keypick">
      <legend className="sr-only">{legend}</legend>
      <div className="keypick__head">
        <span aria-hidden="true">{titled ? null : legend}</span>
        <span className="tnum">{t('form.picked', { n: options.filter((o) => picked.includes(o)).length, all: options.length })}</span>
      </div>
      {options.length >= MANY ? <Input type="search" value={q} placeholder={t('form.filter')} aria-label={`${t('form.filter')} ${legend}`} onChange={(e) => setQ(e.target.value)} /> : null}
      {shown.length === 0 ? <p className="keypick__none">{t('form.noneLeft')}</p> : null}
      <div className="keypick__list">
        {shown.map((o) => (
          <Checkbox key={o} checked={picked.includes(o)} aside={aside?.(o)} onChange={(on) => onChange(on ? [...picked, o] : picked.filter((p) => p !== o))}>
            {label(o)}
          </Checkbox>
        ))}
      </div>
    </fieldset>
  )
}

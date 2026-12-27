import { Check, ChevronDown, SlidersHorizontal, X } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { monoClass } from '../../lib/mono'
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuTrigger } from '../ui/menu'
import { Popover } from '../ui/popover'

export interface FilterOption {
  value: string
  label: ReactNode
  /** Plain text for search and the chip (defaults to `label` when it is a string). */
  text?: string
  mono?: boolean
}

export interface FilterDef {
  key: string
  label: string
  /** The selected value; undefined = not filtering. */
  value: string | undefined
  options: FilterOption[]
  /** Never cleared to "全部" (the window): the pill always shows a value. */
  required?: boolean
  /** Shown instead of the option label (e.g. a custom span). */
  display?: ReactNode
  /**
   * A tag that stands for this filter in the bar when the address says something the select cannot show (it reads "any"). It
   * replaces the label and value of the chip; `clearKey` is the key its clear button clears (default: the filter's own).
   */
  tag?: { content: ReactNode; clearKey?: string }
}

const MAX_VISIBLE = 4

/**
 * The filter bar: at most four filters stay in
 * view, the rest sit behind "更多筛选" with a count of the active ones; an
 * active hidden filter also shows as a chip so nothing filters out of sight.
 * Each filter is one 32 px outline button: "项目 ⌄" when off, a filled
 * "项目 swe-eval ⌄" with its own clear button when on. A required one (the
 * window) always shows its value and is never filled: it narrows nothing.
 * `onChange(key, undefined)` clears one.
 *
 * <FilterBar filters={[project, model, result, period, account, key, mode]} onChange={(k, v) => …} onClear={…} />
 */
export function FilterBar({ filters, onChange, onClear, aside }: { filters: FilterDef[]; onChange: (key: string, value: string | undefined) => void; onClear?: () => void; aside?: ReactNode }) {
  const { t } = useTranslation()
  const visible = filters.slice(0, MAX_VISIBLE)
  const more = filters.slice(MAX_VISIBLE)
  const activeMore = more.filter((f) => f.value != null || f.tag)
  const anyActive = filters.some((f) => (f.value != null || f.tag) && !f.required)
  return (
    <div className="fbar" role="group" aria-label={t('common.moreFilters')}>
      <div className="fbar__pills">
        {visible.map((f) => (
          <FilterPill key={f.key} f={f} onChange={onChange} />
        ))}
        {more.length ? (
          <Popover
            label={t('common.moreFilters')}
            width={320}
            triggerClassName="fpill fpill--more"
            content={
              <div className="fmore">
                {more.map((f) => (
                  <label key={f.key} className="fmore__row">
                    <span className="fmore__label">{f.label}</span>
                    <span className="select">
                      <select value={f.value ?? ''} onChange={(e) => onChange(f.key, e.target.value || undefined)}>
                        {f.required ? null : <option value="">{t('common.any')}</option>}
                        {f.options.map((o) => (
                          <option key={o.value} value={o.value}>
                            {o.text ?? (typeof o.label === 'string' ? o.label : o.value)}
                          </option>
                        ))}
                      </select>
                      <ChevronDown size={16} strokeWidth={2} className="select__chev" aria-hidden="true" />
                    </span>
                  </label>
                ))}
              </div>
            }
          >
            <SlidersHorizontal size={14} strokeWidth={2} aria-hidden="true" />
            {t('common.moreFilters')}
            {activeMore.length ? <span className="fpill__n">{activeMore.length}</span> : null}
          </Popover>
        ) : null}
        {activeMore.map((f) => (
          <span key={f.key} className="fchip">
            {f.tag ? (
              f.tag.content
            ) : (
              <>
                <span>{f.label}</span>
                <OptionText f={f} />
              </>
            )}
            <button type="button" className="fchip__x" aria-label={`${t('common.clear')} ${f.label}`} onClick={() => onChange(f.tag?.clearKey ?? f.key, undefined)}>
              <X size={12} strokeWidth={2} aria-hidden="true" />
            </button>
          </span>
        ))}
        {anyActive && onClear ? (
          <button type="button" className="fbar__clear" onClick={onClear}>
            {t('common.clearAll')}
          </button>
        ) : null}
      </div>
      {aside ? <div className="fbar__aside">{aside}</div> : null}
    </div>
  )
}

function OptionText({ f }: { f: FilterDef }) {
  if (f.display) return <span className="fpill__value">{f.display}</span>
  const o = f.options.find((x) => x.value === f.value)
  return <span className={['fpill__value', o ? monoOf(o) : undefined].filter(Boolean).join(' ')}>{o?.label ?? f.value}</span>
}

const monoOf = (o: FilterOption): string | undefined => (o.mono ? monoClass(o.text ?? (typeof o.label === 'string' ? o.label : o.value)) : undefined)

function FilterPill({ f, onChange }: { f: FilterDef; onChange: (key: string, value: string | undefined) => void }) {
  const { t } = useTranslation()
  const on = f.value != null || !!f.display
  return (
    <span className={on && !f.required ? 'fpill is-on' : 'fpill'}>
      <Menu>
        <MenuTrigger asChild>
          <button type="button" className="fpill__btn">
            <span className="fpill__label">{f.label}</span>
            {on ? <OptionText f={f} /> : null}
            <ChevronDown size={14} strokeWidth={2} className="fpill__chev" aria-hidden="true" />
          </button>
        </MenuTrigger>
        <MenuContent align="start">
          <MenuLabel>{f.label}</MenuLabel>
          {f.required ? null : (
            <>
              <MenuItem onSelect={() => onChange(f.key, undefined)}>
                <span className="menu__check">{f.value == null ? <Check size={16} strokeWidth={2} /> : null}</span>
                {t('common.any')}
              </MenuItem>
              <MenuSeparator />
            </>
          )}
          {f.options.map((o) => (
            <MenuItem key={o.value} onSelect={() => onChange(f.key, o.value)}>
              <span className="menu__check">{f.value === o.value ? <Check size={16} strokeWidth={2} /> : null}</span>
              <span className={monoOf(o)}>{o.label}</span>
            </MenuItem>
          ))}
        </MenuContent>
      </Menu>
      {on && !f.required ? (
        <button type="button" className="fpill__x" aria-label={`${t('common.clear')} ${f.label}`} onClick={() => onChange(f.key, undefined)}>
          <X size={12} strokeWidth={2} aria-hidden="true" />
        </button>
      ) : null}
    </span>
  )
}

import { ChevronDown, CircleAlert } from 'lucide-react'
import { forwardRef, useId, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react'

/** Label, control, hint and error in a column. Pass the control as children; ids are wired by `id`. */
export function Field({ label, hint, error, htmlFor, children }: { label: ReactNode; hint?: ReactNode; error?: ReactNode; htmlFor?: string; children: ReactNode }) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={htmlFor}>
        {label}
      </label>
      {children}
      {error ? (
        <span className="field__error" role="alert">
          <CircleAlert size={14} strokeWidth={2} aria-hidden="true" />
          {error}
        </span>
      ) : hint ? (
        <span className="field__hint">{hint}</span>
      ) : null}
    </div>
  )
}

type InputProps = Omit<InputHTMLAttributes<HTMLInputElement>, 'prefix' | 'size'> & { prefix?: ReactNode; suffix?: ReactNode; invalid?: boolean; size?: 'sm' | 'md' }

/** Geist Input: 32px (sm) or 36px (md), hairline ring, neutral focus ring. */
export const Input = forwardRef<HTMLInputElement, InputProps>(function Input(
  { prefix, suffix, invalid, size = 'sm', disabled, className, ...rest },
  ref,
) {
  return (
    <div className={['input', size === 'md' ? 'input--md' : '', className ?? ''].filter(Boolean).join(' ')} data-invalid={invalid || undefined} data-disabled={disabled || undefined}>
      {prefix ? <span className="input__affix">{prefix}</span> : null}
      <input ref={ref} disabled={disabled} aria-invalid={invalid || undefined} {...rest} />
      {suffix ? <span className="input__affix">{suffix}</span> : null}
    </div>
  )
})

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement> & { invalid?: boolean }>(function Textarea(
  { invalid, disabled, ...rest },
  ref,
) {
  return (
    <div className="input input--area" data-invalid={invalid || undefined} data-disabled={disabled || undefined}>
      <textarea ref={ref} disabled={disabled} aria-invalid={invalid || undefined} {...rest} />
    </div>
  )
})

/** Geist Select: a native select in the input frame, chevron on the right. */
export const Select = forwardRef<HTMLSelectElement, Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size'> & { invalid?: boolean; size?: 'sm' | 'md' }>(function Select(
  { invalid, disabled, size = 'sm', children, className, ...rest },
  ref,
) {
  return (
    <div className={['select', size === 'md' ? 'select--md' : '', className ?? ''].filter(Boolean).join(' ')} data-invalid={invalid || undefined} data-disabled={disabled || undefined}>
      <select ref={ref} disabled={disabled} aria-invalid={invalid || undefined} {...rest}>
        {children}
      </select>
      <ChevronDown size={16} strokeWidth={2} className="select__chev" aria-hidden="true" />
    </div>
  )
})

export function useFieldId(prefix = 'f') {
  return `${prefix}-${useId().replace(/:/g, '')}`
}

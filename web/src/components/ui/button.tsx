import { forwardRef, type ButtonHTMLAttributes } from 'react'

export type ButtonVariant = 'primary' | 'secondary' | 'tertiary' | 'ghost' | 'danger'
export type ButtonSize = 'xs' | 'sm' | 'md'

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant
  size?: ButtonSize
  icon?: boolean
}

/** Class names for the one button look, for links that must look like buttons. */
export function buttonClass(variant: ButtonVariant = 'secondary', size: ButtonSize = 'sm', icon = false, extra?: string) {
  return ['btn', `btn--${variant}`, `btn--${size}`, icon ? 'btn--icon' : '', extra ?? ''].filter(Boolean).join(' ')
}

/**
 * The one button (Geist Button). primary = ink, secondary = outlined,
 * tertiary = text-only, ghost = muted text-only, danger = red. Sizes: xs 24,
 * sm 32 (default, Geist "small"), md 36. `icon` makes it square.
 */
export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = 'secondary', size = 'sm', icon = false, className, type = 'button', ...rest },
  ref,
) {
  return <button ref={ref} type={type} className={buttonClass(variant, size, icon, className)} {...rest} />
})

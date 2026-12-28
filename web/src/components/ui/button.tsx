import { cva } from 'class-variance-authority'
import { forwardRef, type ButtonHTMLAttributes } from 'react'
import { cn } from '../../lib/cn'

export type ButtonVariant = 'primary' | 'secondary' | 'tertiary' | 'ghost' | 'danger' | 'solid' | 'line'
export type ButtonSize = 'xs' | 'sm' | 'md' | 'lg'

const buttonVariants = cva('btn', {
  variants: {
    variant: {
      primary: 'btn--primary',
      solid: 'btn--primary',
      secondary: 'btn--secondary',
      line: 'btn--secondary',
      tertiary: 'btn--tertiary',
      ghost: 'btn--ghost',
      danger: 'btn--danger',
    },
    size: {
      xs: 'btn--xs',
      sm: 'btn--sm',
      md: 'btn--md',
      lg: 'btn--lg',
    },
    icon: {
      true: 'btn--icon',
      false: '',
    },
  },
  defaultVariants: {
    variant: 'secondary',
    size: 'sm',
    icon: false,
  },
})

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant
  size?: ButtonSize
  icon?: boolean
}

export function buttonClass(variant: ButtonVariant = 'secondary', size: ButtonSize = 'sm', icon = false, extra?: string) {
  return cn(buttonVariants({ variant, size, icon }), extra)
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = 'secondary', size = 'sm', icon = false, className, type = 'button', ...rest },
  ref,
) {
  return <button ref={ref} type={type} className={buttonClass(variant, size, icon, className)} {...rest} />
})

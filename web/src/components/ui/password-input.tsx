import { Eye, EyeOff } from 'lucide-react'
import { forwardRef, useState, type ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './button'
import { Input } from './field'

/** A password as typed, never trimmed or corrected; the button at its end shows and hides it. `name` says which one, for the button's label. */
export const PasswordInput = forwardRef<HTMLInputElement, Omit<ComponentProps<typeof Input>, 'type' | 'suffix' | 'name'> & { name: string }>(function PasswordInput({ name, ...rest }, ref) {
  const { t } = useTranslation()
  const [shown, setShown] = useState(false)
  const Icon = shown ? EyeOff : Eye
  return (
    <Input
      ref={ref}
      type={shown ? 'text' : 'password'}
      autoCapitalize="none"
      autoCorrect="off"
      spellCheck={false}
      className="input--password"
      {...rest}
      suffix={
        <Button variant="ghost" size="xs" icon aria-label={t(shown ? 'auth.hide' : 'auth.show', { name })} aria-pressed={shown} onClick={() => setShown(!shown)}>
          <Icon size={16} strokeWidth={2} aria-hidden="true" />
        </Button>
      }
    />
  )
})

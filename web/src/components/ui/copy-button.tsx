import { Check, Copy, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, type ButtonSize, type ButtonVariant } from './button'
import { Tooltip } from './tooltip'

/**
 * Copies text. The console is often served over plain http, where
 * navigator.clipboard is missing, so it falls back to a hidden textarea and
 * execCommand.
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    /* fall through to the textarea path */
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.position = 'fixed'
  ta.style.top = '0'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  ta.remove()
  return ok
}

/**
 * Icon button (or labelled button with `showLabel`) that copies `text` and
 * confirms in place for 1.5 s. `label` names what is copied ("复制调用 ID").
 */
export function CopyButton({
  text,
  label,
  showLabel = false,
  variant = 'tertiary',
  size = 'xs',
}: {
  text: string
  label?: string
  showLabel?: boolean
  variant?: ButtonVariant
  size?: ButtonSize
}) {
  const { t } = useTranslation()
  const [state, setState] = useState<'idle' | 'done' | 'failed'>('idle')
  useEffect(() => {
    if (state === 'idle') return
    const id = window.setTimeout(() => setState('idle'), 1500)
    return () => window.clearTimeout(id)
  }, [state])
  const name = label ?? t('common.copy')
  const Icon = state === 'done' ? Check : state === 'failed' ? X : Copy
  const status = state === 'done' ? t('common.copied') : state === 'failed' ? t('common.copyFailed') : name
  const button = (
    <Button
      variant={variant}
      size={size}
      icon={!showLabel}
      aria-label={showLabel ? undefined : name}
      className={state === 'done' ? 'copy-btn is-done' : 'copy-btn'}
      onClick={async (e) => {
        e.stopPropagation()
        setState((await copyText(text)) ? 'done' : 'failed')
      }}
    >
      <Icon size={14} strokeWidth={2} aria-hidden="true" />
      {showLabel ? <span>{state === 'idle' ? name : status}</span> : null}
      <span className="sr-only" aria-live="polite">
        {state === 'idle' ? '' : status}
      </span>
    </Button>
  )
  return showLabel ? button : <Tooltip content={status}>{button}</Tooltip>
}

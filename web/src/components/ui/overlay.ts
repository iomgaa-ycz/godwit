import { useEffect, useLayoutEffect, useRef, type KeyboardEvent as ReactKeyboardEvent } from 'react'

export type FocusableElement = HTMLElement | SVGElement

const TRANSIENT_OVERLAY_SELECTOR = '.pop, .tip, .menu'

const COMMAND_OVERLAY_SELECTOR = '.cmd, .cmd-overlay'

export function isFocusableTarget(el: unknown): el is FocusableElement {
  return (
    (el instanceof HTMLElement || el instanceof SVGElement) &&
    el !== document.body &&
    el !== document.documentElement
  )
}

export function isUsableFocusTarget(el: FocusableElement | null | undefined): el is FocusableElement {
  if (!el || !el.isConnected) return false
  if (el instanceof HTMLButtonElement && el.disabled) return false
  return !el.hasAttribute('disabled') && el.getAttribute('aria-disabled') !== 'true'
}

function resolveOpener(raw: unknown, excludeSelector: string): FocusableElement | null {
  if (!isFocusableTarget(raw) || raw.closest(excludeSelector)) return null
  if (raw.closest(TRANSIENT_OVERLAY_SELECTOR)) {
    const trigger = resolveTransientTrigger(raw)
    return trigger && !trigger.closest(excludeSelector) ? trigger : null
  }
  const ctrl = raw.closest('button, a, [tabindex]')
  return isFocusableTarget(ctrl) && !ctrl.closest(excludeSelector) ? ctrl : raw
}

export function isInsideCommandOverlay(el: Element): boolean {
  return el.closest(COMMAND_OVERLAY_SELECTOR) !== null
}

export function resolveTransientTrigger(el: Element | null): FocusableElement | null {
  if (!el) return null
  const overlay = el.closest(TRANSIENT_OVERLAY_SELECTOR)
  if (!overlay?.id) return null
  const escaped =
    typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
      ? CSS.escape(overlay.id)
      : overlay.id.replace(/["\\]/g, '\\$&')
  const trigger = document.querySelector(`[aria-controls="${escaped}"]`)
  return isFocusableTarget(trigger) ? trigger : null
}

export function captureOverlayOpener(sourceEl?: FocusableElement | null): {
  opener: FocusableElement | null
  fallbackOpener: FocusableElement | null
} {
  const active = sourceEl ?? (isFocusableTarget(document.activeElement) ? document.activeElement : null)
  return {
    opener: active,
    fallbackOpener: resolveTransientTrigger(active),
  }
}

let commandOverlayActive = false

export function setCommandOverlayActive(active: boolean): void {
  commandOverlayActive = active
}

export function isCommandOverlayActive(): boolean {
  return commandOverlayActive || document.querySelector('.cmd') !== null
}

export function prepareCommandOverlayOpen(): void {
  setCommandOverlayActive(true)
  if (document.querySelector('.menu')) {
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
  }
}

export function ignoreRepeatEnter(e: ReactKeyboardEvent): void {
  if (e.key === 'Enter' && e.repeat) e.preventDefault()
}

export function suppressRepeatEnterUntilKeyUp(): void {
  const stop = (ev: KeyboardEvent) => {
    if (ev.key === 'Enter' && ev.repeat) ev.preventDefault()
  }
  const clear = () => {
    window.removeEventListener('keydown', stop, true)
    window.removeEventListener('keyup', onKeyUp, true)
    window.removeEventListener('blur', clear)
  }
  const onKeyUp = (ev: KeyboardEvent) => {
    if (ev.key === 'Enter') clear()
  }
  window.addEventListener('keydown', stop, true)
  window.addEventListener('keyup', onKeyUp, true)
  window.addEventListener('blur', clear)
}

export function useReturnFocus(
  open: boolean,
  returnFocus?: () => FocusableElement | null,
  excludeSelector = '.dialog',
): (e: Event) => void {
  const opener = useRef<FocusableElement | null>(
    open ? resolveOpener(document.activeElement, excludeSelector) : null,
  )
  const returnFocusRef = useRef(returnFocus)
  useLayoutEffect(() => {
    returnFocusRef.current = returnFocus
  })
  useEffect(() => {
    if (open) return
    const record = (raw: unknown) => {
      const target = resolveOpener(raw, excludeSelector)
      if (target) opener.current = target
    }
    const onFocusIn = (e: Event) => record(isFocusableTarget(e.target) ? e.target : document.activeElement)
    const onPointer = (e: Event) => record(e.target)
    document.addEventListener('focusin', onFocusIn, true)
    document.addEventListener('pointerdown', onPointer, true)
    document.addEventListener('click', onPointer, true)
    return () => {
      document.removeEventListener('focusin', onFocusIn, true)
      document.removeEventListener('pointerdown', onPointer, true)
      document.removeEventListener('click', onPointer, true)
    }
  }, [open, excludeSelector])

  return (e: Event) => {
    const explicit = returnFocusRef.current?.() ?? null
    const target =
      explicit && isUsableFocusTarget(explicit)
        ? explicit
        : opener.current && isUsableFocusTarget(opener.current)
          ? opener.current
          : null
    if (target) {
      e.preventDefault()
      target.focus({ preventScroll: true })
    }
  }
}

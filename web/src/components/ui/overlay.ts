import { useEffect, useLayoutEffect, useRef, type KeyboardEvent as ReactKeyboardEvent } from 'react'

export type FocusableElement = HTMLElement | SVGElement

/** Transient floating layers whose contents unmount on dismiss (popovers, tooltips/peeks, menus). */
const TRANSIENT_OVERLAY_SELECTOR = '.pop, .tip, .menu'

/** Command palette layer (panel + backdrop). */
const COMMAND_OVERLAY_SELECTOR = '.cmd, .cmd-overlay'

/** Elements that can hold focus cleanly when returning from a closed overlay. */
export function isFocusableTarget(el: unknown): el is FocusableElement {
  return (
    (el instanceof HTMLElement || el instanceof SVGElement) &&
    el !== document.body &&
    el !== document.documentElement
  )
}

/** True when a focus target is still mounted and enabled so `.focus()` will actually move focus. */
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

/** True when `el` is inside the command palette or its backdrop. */
export function isInsideCommandOverlay(el: Element): boolean {
  return el.closest(COMMAND_OVERLAY_SELECTOR) !== null
}

/**
 * Resolve an element inside a transient popover/tooltip/menu back to the persistent
 * trigger control (`[aria-controls="<overlay.id>"]`), if one exists and is focusable.
 */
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

/**
 * Capture the opener of a sheet/drawer: prefers `sourceEl` (or current active element)
 * while preserving the persistent trigger behind any transient `.pop` / `.tip` / `.menu`.
 */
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

/**
 * Explicit coordination state for the command palette (`⌘K` / `/`).
 * Prevents a closing dropdown menu, popover or peek card's `onCloseAutoFocus`
 * from asynchronously stealing focus away from the command palette input.
 */
let commandOverlayActive = false

export function setCommandOverlayActive(active: boolean): void {
  commandOverlayActive = active
}

export function isCommandOverlayActive(): boolean {
  return commandOverlayActive || document.querySelector('.cmd') !== null
}

/**
 * Mark the command palette as active and dismiss any open dropdown menu so its
 * `onCloseAutoFocus` yields focus cleanly to the command palette input.
 */
export function prepareCommandOverlayOpen(): void {
  setCommandOverlayActive(true)
  if (document.querySelector('.menu')) {
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
  }
}

/** Prevent held-down Enter auto-repeat from re-activating a focused trigger button. */
export function ignoreRepeatEnter(e: ReactKeyboardEvent): void {
  if (e.key === 'Enter' && e.repeat) e.preventDefault()
}

/**
 * After closing an overlay via Enter while staying on the same location, swallow
 * remaining auto-repeated Enter keydowns until the key is released or window blurs.
 */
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

/**
 * Track the last stable focus target before an overlay opens and restore focus to
 * it with `preventScroll: true` when the overlay closes.
 *
 * - Focus inside `excludeSelector` (the overlay itself) is ignored.
 * - Focus inside transient layers (`.pop`, `.tip`, `.menu`) resolves deterministically
 *   to their persistent `[aria-controls]` trigger so closing the overlay never drops
 *   focus to `document.body`.
 */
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

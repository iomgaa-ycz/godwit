// What the shell holds of a Codex login: the dialog's input, and whether the
// login has begun. A dialog that has not begun is only a form, and leaves with
// the page that opened it; one that has begun is tracked until it ends.

import { createStore } from '../../lib/store'
import type { LoginInit } from './CodexLogin'

export const loginStore = createStore<LoginInit | null>(null)
const begun = createStore(false)
/** The form that opened the dialog has gone away: whatever it asked for in the dialog is no longer to be shown. */
export const formLeft = createStore(false)
let openerEl: HTMLElement | null = null

export function loginOpener(): HTMLElement | null {
  return openerEl?.isConnected ? openerEl : null
}

export function openCodexLogin(init: LoginInit): void {
  openerEl = document.activeElement instanceof HTMLElement ? document.activeElement : null
  begun.set(false)
  formLeft.set(false)
  loginStore.set(init)
}

export function closeCodexLogin(): void {
  loginStore.set(null)
  begun.set(false)
  formLeft.set(false)
}

/**
 * The dialog `init` calls this when it sends the start of its login, and again
 * with `false` if the gateway refused. From the send on, a login may be running
 * on the gateway. A dialog that is no longer the shell's one (closed, replaced
 * by another login) changes nothing. A refused start of a dialog whose form has
 * already gone takes the dialog, and the proxy typed in it, along.
 */
export function markLoginStarted(init: LoginInit, on = true): void {
  if (loginStore.get() !== init) return
  begun.set(on)
  if (!on && formLeft.get()) closeCodexLogin()
}

/** The form that opened the dialog went away: a dialog still asking for input goes, one tracking a login stays. */
export function leaveCodexLogin(): void {
  formLeft.set(true)
  if (!begun.get()) closeCodexLogin()
}

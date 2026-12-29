import { createStore } from '../../lib/store'
import type { LoginInit } from './CodexLogin'

export const loginStore = createStore<LoginInit | null>(null)
const begun = createStore(false)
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

export function markLoginStarted(init: LoginInit, on = true): void {
  if (loginStore.get() !== init) return
  begun.set(on)
  if (!on && formLeft.get()) closeCodexLogin()
}

export function leaveCodexLogin(): void {
  formLeft.set(true)
  if (!begun.get()) closeCodexLogin()
}

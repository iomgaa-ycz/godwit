// Which of the signed-in user's own panels the shell shows, opened from the
// identity menu, and where focus goes once it closes.

import { createStore } from '../../lib/store'
import { captureOverlayOpener, type FocusableElement } from '../ui/overlay'

export interface AccountPanel {
  kind: 'password' | 'tokens'
  /** The control that stays on the page: the menu's trigger, not the row in the menu that is gone by then. */
  opener: FocusableElement | null
}

export const accountStore = createStore<AccountPanel | null>(null)
export const openAccountPanel = (kind: AccountPanel['kind']): void => {
  const { opener, fallbackOpener } = captureOverlayOpener()
  accountStore.set({ kind, opener: fallbackOpener ?? opener })
}
export const closeAccountPanel = (): void => accountStore.set(null)

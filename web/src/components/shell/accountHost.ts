import { createStore } from '../../lib/store'
import { captureOverlayOpener, type FocusableElement } from '../ui/overlay'

export interface AccountPanel {
  kind: 'password' | 'tokens'
  opener: FocusableElement | null
}

export const accountStore = createStore<AccountPanel | null>(null)
export const openAccountPanel = (kind: AccountPanel['kind']): void => {
  const { opener, fallbackOpener } = captureOverlayOpener()
  accountStore.set({ kind, opener: fallbackOpener ?? opener })
}
export const closeAccountPanel = (): void => accountStore.set(null)

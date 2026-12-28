import { createStore } from '../../lib/store'
import { captureOverlayOpener, type FocusableElement } from '../ui/overlay'

export interface RescuePreviewTarget {
  id: string
  processStart: string
  model?: string
  project?: string | null
  opener?: FocusableElement | null
  fallbackOpener?: FocusableElement | null
}

export const rescueStore = createStore<RescuePreviewTarget | null>(null)
export const openRescueDrawer = (target: Omit<RescuePreviewTarget, 'opener' | 'fallbackOpener'> & { sourceEl?: FocusableElement | null }): void => {
  const { sourceEl, ...rest } = target
  const { opener, fallbackOpener } = captureOverlayOpener(sourceEl)
  rescueStore.set({ ...rest, opener, fallbackOpener })
}
export const closeRescueDrawer = (): void => rescueStore.set(null)

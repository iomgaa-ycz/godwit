import { createStore, readLocal, useStore, writeLocal } from '../lib/store'

export type ThemeChoice = 'system' | 'light' | 'dark'
const KEY = 'godwit.theme'

function initial(): ThemeChoice {
  const v = readLocal(KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

export const themeStore = createStore<ThemeChoice>(initial())

export function applyTheme(choice: ThemeChoice) {
  const root = document.documentElement
  if (choice === 'system') root.removeAttribute('data-theme')
  else root.setAttribute('data-theme', choice)
}

export function setTheme(choice: ThemeChoice) {
  writeLocal(KEY, choice === 'system' ? null : choice)
  applyTheme(choice)
  themeStore.set(choice)
}

export function useTheme(): ThemeChoice {
  return useStore(themeStore)
}

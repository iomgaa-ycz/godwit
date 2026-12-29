import type { Period } from './types'

export const errorCode = (e: unknown): string => {
  if (typeof e !== 'object' || e === null) return 'error'
  const code = (e as { code?: unknown }).code
  return typeof code === 'string' ? code : 'error'
}

export const NO_PROJECT = 'none'

export const DEFAULT_PERIOD: Period = '7d'

export const projectKey = (name: string | null): string => name ?? NO_PROJECT

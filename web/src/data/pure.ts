// Values and helpers that need no data: constants of the console's own
// vocabulary and pure functions over shapes the pages already hold.

import type { Period } from './types'

/** The code a rejected write reports, or 'error' when the rejection carries none. */
export const errorCode = (e: unknown): string => {
  if (typeof e !== 'object' || e === null) return 'error'
  const code = (e as { code?: unknown }).code
  return typeof code === 'string' ? code : 'error'
}

/** The project key of a call that named no project. */
export const NO_PROJECT = 'none'

export const DEFAULT_PERIOD: Period = '7d'

export const projectKey = (name: string | null): string => name ?? NO_PROJECT

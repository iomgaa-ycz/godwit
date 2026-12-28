// The words of a failed sign-in, set-up or password change. They come from the
// code alone; a ban that says how long it lasts says so here too.

import type { TFunction } from 'i18next'
import type { ActionState } from '../../data'
import { fmtDur } from '../../lib/format'

const FAULTS = new Set(['network_error', 'insecure_transport', 'cross_origin', 'remote_disabled'])
const MINUTE = 60

/** `words` are the form's own answers by code, `other` its sentence for a code nobody words. */
export function problemOf(t: TFunction, { error, failure }: Pick<ActionState<unknown>, 'error' | 'failure'>, words: Readonly<Record<string, string>>, other: string): string | null {
  if (error === null) return null
  const own = words[error]
  if (own !== undefined) return t(own)
  if (error === 'auth_busy') return t('auth.busy')
  if (FAULTS.has(error)) return t(`session.fault.${error}`)
  if (error !== 'banned') return t(other)
  const wait = failure?.retry_after_s
  if (!wait) return t('auth.banned')
  return t('auth.bannedFor', { wait: fmtDur((wait < MINUTE ? wait : Math.ceil(wait / MINUTE) * MINUTE) * 1000, t) })
}

/** The gateway's own bounds of a password, counted in characters. */
export const passwordFits = (password: string): boolean => {
  const n = [...password].length
  return n >= 8 && n <= 128
}

import type { TFunction } from 'i18next'
import type { ActionState } from '../../data'
import { fmtDur } from '../../lib/format'

const FAULTS = new Set(['network_error', 'insecure_transport', 'cross_origin', 'remote_disabled'])
const MINUTE = 60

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

export const passwordFits = (password: string): boolean => {
  const n = [...password].length
  return n >= 8 && n <= 128
}

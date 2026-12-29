import type { TFunction } from 'i18next'
import type { ActionState } from '../../data'
import { problemOf } from '../account/problem'

const WORDS = {
  bad_request: 'failed.refused',
  invalid_scope: 'failed.scope',
  name_conflict: 'failed.conflict',
  key_limit_exceeded: 'failed.limit',
  rate_limited: 'failed.rate',
  key_depth_exceeded: 'failed.depth',
  key_not_active: 'failed.inactive',
  not_found: 'failed.gone',
  forbidden: 'failed.forbidden',
  browser_session_required: 'browserOnly',
} as const

export type KeyWriteState = Pick<ActionState<unknown>, 'pending' | 'error' | 'failure' | 'cls'>

export const keyProblem = (t: TFunction, state: KeyWriteState, unknown: string): string | null => (state.cls === 'U' ? t(unknown) : problemOf(t, state, WORDS, 'failed.other'))

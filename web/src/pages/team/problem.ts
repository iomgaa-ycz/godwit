import type { TFunction } from 'i18next'
import { problemOf } from '../../components/account/problem'
import type { ActionState } from '../../data'

const WORDS = {
  bad_request: 'failed.refused',
  name_conflict: 'failed.conflict',
  last_admin_protected: 'failed.lastAdmin',
  config_read_only: 'failed.config',
  user_not_disabled: 'failed.notDisabled',
  not_found: 'failed.gone',
  forbidden: 'failed.forbidden',
  browser_session_required: 'browserOnly',
} as const

type Failed = Pick<ActionState<unknown>, 'error' | 'failure' | 'cls'>

/** The sentence of a failed team write, null while there is none. `refused` replaces the one for a refused body where the form knows more. */
export const teamProblem = (t: TFunction, state: Failed, refused = 'failed.refused'): string | null =>
  state.error !== null && state.cls === 'U' ? t('failed.unknown') : problemOf(t, state, { ...WORDS, bad_request: refused }, 'failed.other')

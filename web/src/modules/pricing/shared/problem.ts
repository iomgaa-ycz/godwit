import type { TFunction } from 'i18next'
import { problemOf } from '../../../components/account/problem'
import type { ActionState } from '../../../data'

const WORDS = {
  price_not_convertible: 'failed.convert',
  revision_conflict: 'failed.conflict',
  too_many_overrides: 'failed.full',
  pricing_unavailable: 'failed.off',
  account_not_found: 'failed.account',
  not_found: 'failed.gone',
  bad_request: 'failed.refused',
  forbidden: 'failed.forbidden',
  browser_session_required: 'browserOnly',
} as const

export const priceProblem = (t: TFunction, state: ActionState<unknown>): string | null => (state.cls === 'U' ? t('failed.unknown') : problemOf(t, state, WORDS, 'failed.other'))

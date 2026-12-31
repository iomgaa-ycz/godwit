import type { TFunction } from 'i18next'
import { problemOf } from '../../../components/account/problem'
import type { ActionState } from '../../../data'

const WORDS = {
  bad_request: 'failed.refused',
  not_found: 'failed.gone',
  key_not_active: 'failed.inactive',
  config_read_only: 'failed.config',
  too_many_budgets: 'failed.limit',
  pricing_unavailable: 'failed.pricing',
  budgets_unavailable: 'failed.off',
  rate_limited: 'failed.rate',
  forbidden: 'failed.forbidden',
  browser_session_required: 'browserOnly',
} as const

export const budgetProblem = (t: TFunction, state: ActionState<unknown>, act: 'create' | 'edit' | 'reset' | 'delete'): string | null =>
  state.cls === 'U' ? t(`failed.${act}Unknown`) : problemOf(t, state, WORDS, 'failed.other')

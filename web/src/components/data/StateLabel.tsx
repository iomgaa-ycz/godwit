import type { ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { fmtClock } from '../../lib/format'
import { KNOWN_REASONS, KNOWN_STATES, reasonBesideState } from '../../data/views/accounts'
import type { WireState } from '../../data'
import { STATE_META, UNKNOWN_STATE_META } from './meta'

export function StateLabel({
  state,
  suffix,
  compact,
  align,
  reason,
  until,
}: {
  state: string
  suffix?: ReactNode
  compact?: boolean
  align?: boolean
  reason?: string | null
  until?: string | null
}) {
  const { t } = useTranslation()
  const known = KNOWN_STATES.has(state)
  const meta = known ? STATE_META[state as WireState] : UNKNOWN_STATE_META
  const Icon = meta.icon
  const normal = state === 'normal'
  const iconless = normal || state === 'quota_tight'
  const untilMs = until ? Date.parse(until) : NaN
  const limited = state === 'cooling' && reason === 'rate_limit' && Number.isFinite(untilMs)
  const extra = limited || normal ? null : reasonBesideState(state, reason)
  const reasonWord = extra ? (KNOWN_REASONS.has(extra) ? t(`acctReason.${extra}`) : t('acctReason.unknown', { value: extra })) : null
  return (
    <span className={['state', `state--${meta.tone}`, compact ? 'state--compact' : ''].filter(Boolean).join(' ')}>
      {iconless ? align ? <span className="state__slot" aria-hidden="true" /> : null : <Icon size={compact ? 14 : 16} strokeWidth={2} aria-hidden="true" />}
      <span className="state__text">
        {limited ? <Trans i18nKey="state.coolingRateLimited" values={{ time: fmtClock(untilMs) }} components={{ t: <span className="mono" /> }} /> : known ? t(`state.${state}`) : t('state.unknown', { value: state })}
        {reasonWord ? <span className="state__reason">{reasonWord}</span> : null}
      </span>
      {suffix ? <span className="state__suffix">{suffix}</span> : null}
    </span>
  )
}

export function ProjectState({ status }: { status: 'running' | 'quiet' }) {
  const { t } = useTranslation()
  return <span className={status === 'running' ? 'pstate pstate--running' : 'pstate'}>{t(`projectState.${status}`)}</span>
}

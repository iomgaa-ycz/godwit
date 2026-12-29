import { useTranslation } from 'react-i18next'
import type { CallRow } from '../../data'
import { callOutcomeKey, callWhyKey, type RescueOutcome } from '../../data/views/rescue'

export type OutcomeKey = RescueOutcome

export const outcomeKey = callOutcomeKey

const DOT: Record<OutcomeKey, string> = { first_try: 'first', recovered: 'absorbed', undetermined: 'neutral', not_recovered: 'bad', refused: 'other', other: 'other', running: 'running' }

export const whyOf = callWhyKey

const NBSP = String.fromCharCode(0xa0)

export function OutcomeWord({ call }: { call: Pick<CallRow, 'segment' | 'outcome' | 'reason' | 'stop'> }) {
  const { t } = useTranslation()
  const key = outcomeKey(call)
  const reason = key === 'not_recovered' ? whyOf(call) : null
  const why = reason ? t(`reasonShort.${reason}`) : null
  return (
    <span className={`outcome outcome--${key}`} title={key === 'undetermined' ? t('hint.undetermined') : undefined}>
      <span className={`odot odot--${DOT[key]}`} aria-hidden="true" />
      {t(`result.${key}`)}
      {why ? <span className="outcome__why">{` ·${NBSP}${why}`}</span> : null}
    </span>
  )
}

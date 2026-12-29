import { useTranslation } from 'react-i18next'
import type { CallRow } from '../../data'
import { callOutcomeKey, callWhyKey, type RescueOutcome } from '../../data/views/rescue'

export type OutcomeKey = RescueOutcome

/** A call's outcome as one key: the five segments, `refused` for the one ending that has a count of its own, `running` while it runs. */
export const outcomeKey = callOutcomeKey

const DOT: Record<OutcomeKey, string> = { first_try: 'first', recovered: 'absorbed', undetermined: 'neutral', not_recovered: 'bad', refused: 'other', other: 'other', running: 'running' }

/** Why a call was not recovered, from the record's own words: its reason first, then its outcome, then the stop it names. */
export const whyOf = callWhyKey

/** Holds the point to the reason it opens, so a line never ends in a bare point. */
const NBSP = String.fromCharCode(0xa0)

/** A call's outcome as one dot and one word. A call that was not recovered says why in plain words after the word; an undetermined one says what that means. */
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
